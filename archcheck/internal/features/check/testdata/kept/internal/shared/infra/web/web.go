package web

import "net/http"

type Router struct{ mux http.ServeMux }

func (r *Router) Handle(path string, h func(id string) error) {
	r.mux.HandleFunc(path, func(w http.ResponseWriter, q *http.Request) {
		if err := h(q.PathValue("id")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})
}
