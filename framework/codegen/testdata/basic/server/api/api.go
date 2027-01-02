package api

import (
	"net/http"

	"github.com/gowove/wove/contract"
)

// GET /api/health, a plain handler without generated types.
var Health = contract.Handler{Method: http.MethodGet, Path: "health", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})}
