package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type Server struct {
	HTTP   *http.Server
	Logger *slog.Logger
}

func New(address string, handler http.Handler, logger *slog.Logger) *Server {
	return &Server{
		HTTP: &http.Server{
			Addr:              address,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       90 * time.Second,
			BaseContext: func(net.Listener) context.Context {
				return context.Background()
			},
		},
		Logger: logger,
	}
}

func (s *Server) Listen() error {
	s.Logger.Info("http server listening", "address", s.HTTP.Addr)
	err := s.HTTP.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.HTTP.Shutdown(ctx)
}
