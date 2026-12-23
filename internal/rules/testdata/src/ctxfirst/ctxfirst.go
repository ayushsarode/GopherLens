package ctxfirst

import "context"

func BadOrder(n int, ctx context.Context) error { // want `context.Context should be the first parameter`
	_ = ctx
	_ = n
	return nil
}

func GoodOrder(ctx context.Context, n int) error {
	_ = ctx
	_ = n
	return nil
}

func NoContext(n int) error {
	_ = n
	return nil
}

type ContextAlias = context.Context
type ContextPointer = *context.Context

func Aliased(a, b int, ctx ContextAlias)  {} // want `it is parameter 3`
func Pointer(n int, ctx *context.Context) {}
func PointerAlias(int, ContextPointer)    {}

type Server struct{}

func (s *Server) Handle(w int, ctx context.Context) { // want `context.Context should be the first parameter`
	_ = s
	_ = w
	_ = ctx
}
