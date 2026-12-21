package netapi

import (
	"context"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Router struct{ patterns map[string]Handler }

func (r *Router) Handle(method string, handler Handler) {
	if method == "" || handler == nil {
		panic("invalid API route")
	}
	if r.patterns == nil {
		r.patterns = make(map[string]Handler)
	}
	if _, exists := r.patterns[method]; exists {
		panic("duplicate API route: " + method)
	}
	r.patterns[method] = handler
}

func (r *Router) HandleFunc(method string, handler HandlerFunc) {
	r.Handle(method, handler)
}

func (r *Router) Lookup(method string) (Handler, bool) {
	handler, ok := r.patterns[method]
	return handler, ok
}

func (r *Router) ServeAPI(ctx context.Context, req *Request) (any, error) {
	if handler, ok := r.Lookup(req.Method); ok {
		return handler.ServeAPI(ctx, req)
	}
	return nil, &MethodNotFoundError{req.Method}
}

func (*MethodNotFoundError) ErrorCode() apitypes.ErrorCode { return "method_not_found" }

type CodeError struct {
	Code apitypes.ErrorCode
	Err  error
}

func (e *CodeError) Error() string                 { return e.Err.Error() }
func (e *CodeError) Unwrap() error                 { return e.Err }
func (e *CodeError) ErrorCode() apitypes.ErrorCode { return e.Code }

type LocalMethodError struct{ Method string }

func (*LocalMethodError) Error() string { return "forbidden: method requires a local socket" }
