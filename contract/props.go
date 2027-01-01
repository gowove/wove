package contract

// Props is what an adapter receives to render a page: every named loader's
// result and every shared value (contracts/page.md). It's final: nothing
// changes it after the adapter receives it, and the adapter must not change it.
type Props struct {
	// Loaders holds each named loader's result, the page's and its layout's.
	Loaders map[string]Result
	// Shared holds each shared value by name.
	Shared map[string]any
}

// Result is one loader's result, as the view receives it: data plus an error,
// like Nuxt's useFetch returns { data, error }.
type Result struct {
	// Data is the loader's data, or nil if it failed.
	Data any `json:"data"`
	// Error is set if the loader failed with an ordinary error.
	Error *ResultError `json:"error"`
}

// ResultError is a failed loader's error as the view sees it
// (decision 0043): a status and a message. In production the message is only
// the error's public message.
type ResultError struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

// Data returns a loader's data as T, and whether it's there with that type.
func Data[T any](p Props, loader string) (T, bool) {
	var zero T
	r, ok := p.Loaders[loader]
	if !ok || r.Error != nil {
		return zero, false
	}
	v, ok := r.Data.(T)
	return v, ok
}
