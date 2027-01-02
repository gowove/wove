package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"

	"github.com/gowove/wove/contract"
)

// server is the built app: it runs the request flow for pages and API routes.
type server struct {
	opts     Options
	renderer contract.Renderer
	desc     contract.Description
	router   *router
	shared   []contract.SharedValue
	deps     contract.Dependencies
}

type paramsKey struct{}

// Params returns the route parameters of an API request.
func Params(r *http.Request) map[string]string {
	p, _ := r.Context().Value(paramsKey{}).(map[string]string)
	return p
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt, params, ok := s.router.match(r.URL.EscapedPath())
	if ok {
		params, ok = unescapeParams(params)
	}
	if !ok {
		s.renderError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound))
		return
	}
	if rt.apis != nil {
		s.serveAPI(w, r, rt, params)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		s.renderError(w, r, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}
	s.servePage(w, r, rt, params)
}

func (s *server) serveAPI(w http.ResponseWriter, r *http.Request, rt *route, params map[string]string) {
	h, ok := rt.apis[r.Method]
	if !ok && r.Method == http.MethodHead {
		h, ok = rt.apis[http.MethodGet]
	}
	if !ok {
		allowed := ""
		for m := range rt.apis {
			if allowed != "" {
				allowed += ", "
			}
			allowed += m
		}
		w.Header().Set("Allow", allowed)
		writeJSONError(w, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}
	ctx := contract.WithDependencies(context.WithValue(r.Context(), paramsKey{}, params), s.deps)
	defer func() {
		if v := recover(); v != nil {
			s.opts.Logger.Error("panic in API route", "route", rt.pattern, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			writeJSONError(w, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError))
		}
	}()
	h.ServeHTTP(w, r.WithContext(ctx))
}

// unescapeParams decodes route parameters, which the router matched on the
// escaped path so that %2F stays inside one parameter, as in Nuxt. A
// parameter with a "." or ".." segment is refused (404), so it can't be used
// to reach outside a folder.
func unescapeParams(params map[string]string) (map[string]string, bool) {
	for name, raw := range params {
		v, err := url.PathUnescape(raw)
		if err != nil {
			return nil, false
		}
		for _, part := range strings.Split(v, "/") {
			if part == "." || part == ".." {
				return nil, false
			}
		}
		params[name] = v
	}
	return params, true
}

// servePage runs a page's request flow: route middleware, then the loaders
// with the stop ranking, then shared values, then the adapter.
func (s *server) servePage(w http.ResponseWriter, r *http.Request, rt *route, params map[string]string) {
	page := rt.page
	if params == nil {
		params = map[string]string{}
	}
	ctx := contract.WithDependencies(r.Context(), s.deps)

	for _, m := range page.middleware {
		next, panicMsg, err := runMiddleware(ctx, m, r)
		if panicMsg != "" {
			s.opts.Logger.Error("panic in route middleware", "route", rt.pattern, "panic", panicMsg)
			s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(panicMsg))
			return
		}
		if err != nil {
			s.writeStopOrError(w, r, err, rt.pattern)
			return
		}
		ctx = next
	}

	// One scope per request, after middleware so shared calls see what it put
	// on the context, for loaders sharing calls with contract.Once (decision 0052).
	ctx = contract.WithRequestScope(ctx)
	in := contract.Input{Params: params, Query: r.URL.Query()}
	stop, outcomes := runLoaders(ctx, page.loaders, in)
	if stop != nil {
		if stop.panicked {
			s.opts.Logger.Error("panic in loader", "route", rt.pattern, "panic", stop.panicMsg)
			s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(stop.panicMsg))
			return
		}
		s.writeStopOrError(w, r, stop.err, rt.pattern)
		return
	}

	props := contract.Props{
		Loaders: make(map[string]contract.Result, len(outcomes)),
		Shared:  make(map[string]any, len(s.shared)),
	}
	for i, o := range outcomes {
		name := page.loaders[i].loader.LoaderName()
		if o.err != nil {
			s.opts.Logger.Warn("loader failed", "route", rt.pattern, "loader", name, "error", o.err)
			props.Loaders[name] = contract.Result{Error: &contract.ResultError{
				Status:  contract.ErrorStatus(o.err),
				Message: s.errorMessage(o.err),
			}}
			continue
		}
		props.Loaders[name] = contract.Result{Data: o.data}
	}
	for _, v := range s.shared {
		value, panicMsg := sharedValue(ctx, v)
		if panicMsg != "" {
			s.opts.Logger.Error("panic in shared value", "name", v.SharedName(), "panic", panicMsg)
			s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(panicMsg))
			return
		}
		props.Shared[v.SharedName()] = value
	}

	tw := &trackingWriter{ResponseWriter: w}
	panicMsg, err := s.render(tw, r, rt.pattern, page, props)
	switch {
	case panicMsg != "":
		s.opts.Logger.Error("panic while rendering a page", "route", rt.pattern, "panic", panicMsg)
		if !tw.wrote {
			s.renderError(w, r, http.StatusInternalServerError, s.panicMessage(panicMsg))
		}
	case err != nil:
		s.opts.Logger.Error("rendering a page failed", "route", rt.pattern, "error", err)
		if !tw.wrote {
			s.renderError(w, r, http.StatusInternalServerError, s.errorMessage(err))
		}
	}
}

// render computes the title and has the adapter render the page, turning a
// panic in either into a message.
func (s *server) render(w http.ResponseWriter, r *http.Request, pattern string, page *builtPage, props contract.Props) (panicMsg string, err error) {
	defer func() {
		if v := recover(); v != nil {
			panicMsg = fmt.Sprintf("%v\n%s", v, debug.Stack())
		}
	}()
	title := page.page.Head.Title
	if page.page.Head.TitleFunc != nil {
		title = page.page.Head.TitleFunc(props)
	}
	return "", s.renderer.RenderPage(w, r, contract.RenderedPage{
		Route:  pattern,
		View:   page.view,
		Layout: page.layoutView,
		Title:  title,
		Props:  props,
	})
}

func runMiddleware(ctx context.Context, m contract.Middleware, r *http.Request) (next context.Context, panicMsg string, err error) {
	defer func() {
		if v := recover(); v != nil {
			panicMsg = fmt.Sprintf("%v\n%s", v, debug.Stack())
		}
	}()
	next, err = m(ctx, r.WithContext(ctx))
	if next == nil {
		next = ctx
	}
	return next, "", err
}

func sharedValue(ctx context.Context, v contract.SharedValue) (value any, panicMsg string) {
	defer func() {
		if p := recover(); p != nil {
			panicMsg = fmt.Sprintf("%v\n%s", p, debug.Stack())
		}
	}()
	return v.Value(ctx), ""
}

// writeStopOrError writes an explicit stop, or an error page for an ordinary
// error (a failed required loader or middleware).
func (s *server) writeStopOrError(w http.ResponseWriter, r *http.Request, err error, pattern string) {
	if stop, ok := contract.AsStop(err); ok {
		if stop.IsRedirect() {
			s.redirect(w, r, stop.Location, stop.Status)
			return
		}
		s.renderError(w, r, stop.Status, stop.Message)
		return
	}
	s.opts.Logger.Error("a required loader or middleware failed", "route", pattern, "error", err)
	s.renderError(w, r, contract.ErrorStatus(err), s.errorMessage(err))
}

func (s *server) redirect(w http.ResponseWriter, r *http.Request, location string, status int) {
	if status < 300 || status > 399 {
		status = http.StatusFound
	}
	if rw, ok := s.renderer.(contract.RedirectWriter); ok && s.desc.Features.WritesRedirects {
		if err := rw.WriteRedirect(w, r, location, status); err != nil {
			s.opts.Logger.Error("the adapter failed to write a redirect", "error", err)
		}
		return
	}
	http.Redirect(w, r, location, status)
}

// renderError has the adapter render an error page. An invalid status becomes
// 500, and if the adapter panics, a plain 500 is written instead.
func (s *server) renderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	tw := &trackingWriter{ResponseWriter: w}
	defer func() {
		if v := recover(); v != nil {
			s.opts.Logger.Error("panic while rendering an error page", "status", status, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			if !tw.wrote {
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			}
		}
	}()
	if err := s.renderer.RenderError(tw, r, status, message); err != nil {
		s.opts.Logger.Error("rendering an error page failed", "status", status, "error", err)
	}
}

// errorMessage is what visitors see about an ordinary error: its public message
// in production, its full text in development (decision 0043).
func (s *server) errorMessage(err error) string {
	if s.opts.Dev {
		return err.Error()
	}
	return contract.PublicMessage(err)
}

func (s *server) panicMessage(detail string) string {
	if s.opts.Dev {
		return "panic: " + detail
	}
	return http.StatusText(http.StatusInternalServerError)
}

// trackingWriter records whether anything was written, so a failed render can
// still get an error page when nothing reached the client yet.
type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackingWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }
