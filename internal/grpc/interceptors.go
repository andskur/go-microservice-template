// Package grpc provides gRPC server helpers (interceptors, server wiring).
package grpc

import (
	"context"
	"runtime/debug"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"microservice-template/pkg/logger"
)

// loggingInterceptor logs gRPC requests at Info level and errors at Error level.
func loggingInterceptor() grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		method := "unknown"
		if info != nil {
			method = info.FullMethod
		}

		logger.FromContext(ctx).WithField("method", method).Info("grpc request")

		resp, err := handler(ctx, req)

		if err != nil {
			logger.FromContext(ctx).WithField("method", method).
				WithField("code", status.Code(err).String()).
				Error("grpc error")
		}

		return resp, err
	}
}

// recoveryInterceptor recovers from panics in gRPC handlers and returns an Internal error.
func recoveryInterceptor() grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		_ *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (resp interface{}, err error) {
		defer func() {
			if r := recover(); r != nil {
				// Log the panic type and stack only: the value may carry user data.
				logger.FromContext(ctx).Errorf("grpc panic recovered: %T\n%s", r, debug.Stack())
				err = status.Error(codes.Internal, "internal server error")
			}
		}()

		return handler(ctx, req)
	}
}
