package engine

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type formInput struct {
	Name   string   `form:"name"`
	Tags   []string `form:"tags"`
	Count  uint8    `json:"count"`
	Ratio  float64
	Skip   string `form:"-"`
	Hidden string `json:"-"`
	ID     string `query:"id"`
	secret string
}

func TestDecodeForm(t *testing.T) {
	req := func(ct, body string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/p?id=7", strings.NewReader(body))
		r.Header.Set("Content-Type", ct)
		return r
	}
	var in formInput
	values, err := decodeForm(req("application/x-www-form-urlencoded", "name=Ada&tags=a&tags=b&count=3&Ratio=0.5&Skip=x&Hidden=y"), &in, false)
	if err != nil || in.Name != "Ada" || len(in.Tags) != 2 || in.Count != 3 || in.Ratio != 0.5 || in.Skip != "" || in.Hidden != "" || in.secret != "" || in.ID != "7" || values["tags"] != "a" {
		t.Errorf("form: %+v %v %v", in, values, err)
	}
	in = formInput{}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("name", "Grace")
	mw.Close()
	if _, err := decodeForm(req(mw.FormDataContentType(), buf.String()), &in, false); err != nil || in.Name != "Grace" {
		t.Errorf("multipart: %+v %v", in, err)
	}
	in = formInput{}
	values, err = decodeForm(req("application/json", `{"Name":"Lin","count":2,"tags":["x"],"nested":{"a":1},"none":null,"flag":true}`), &in, false)
	if err != nil || in.Name != "Lin" || in.Count != 2 || values["count"] != "2" || values["flag"] != "true" || values["Name"] != "Lin" {
		t.Errorf("json: %+v %v %v", in, values, err)
	}
	for name, c := range map[string]struct {
		r   *http.Request
		dev bool
	}{
		"bad number":      {req("application/x-www-form-urlencoded", "count=many"), false},
		"bad float":       {req("application/x-www-form-urlencoded", "Ratio=x"), false},
		"bad json":        {req("application/json", `{"count":"x"}`), false},
		"bad json in dev": {req("application/json", `{`), true},
		"bad multipart":   {req("multipart/form-data; boundary=x", "nope"), false},
		"bad query":       {httptest.NewRequest(http.MethodPost, "/p?id=7", nil), false},
	} {
		var dst any = &formInput{}
		if name == "bad query" {
			dst = &struct {
				N int `query:"id"`
				M int `query:"m"`
			}{}
			c.r = httptest.NewRequest(http.MethodPost, "/p?m=x", nil)
		}
		if _, err := decodeForm(c.r, dst, c.dev); err == nil {
			t.Errorf("%s must fail", name)
		}
	}
	var n int
	if _, err := decodeForm(req("application/x-www-form-urlencoded", "x=1"), &n, false); err != nil {
		t.Errorf("an input that isn't a struct is left alone: %v", err)
	}
}
