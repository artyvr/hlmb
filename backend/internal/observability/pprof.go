package observability

import (
	"net/http"
	"net/http/pprof"
)

// NewPProfHandler returns a dedicated HTTP mux exposing standard Go pprof endpoints.
// It must ONLY be served on an explicit loopback diagnostic listener
// (MUSICBOX_PPROF_ADDR), never mounted on the public API router or Nginx /api/.
func NewPProfHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	for _, name := range []string{"allocs", "block", "goroutine", "heap", "mutex", "threadcreate"} {
		mux.Handle("/debug/pprof/"+name, pprof.Handler(name))
	}
	return mux
}
