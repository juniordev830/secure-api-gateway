package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	gateway "example.com/secure-api-gateway"
)

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

// Drain active requests on a stop signal, but bound the wait and close
// remaining connections on timeout. Do not cancel active requests merely
// because the process received a shutdown signal.
func serveUntilStopped(ctx context.Context, server *http.Server, listener net.Listener, grace time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		err := server.Shutdown(deadline)
		if err != nil {
			_ = server.Close()
		}
		serveErr := <-done
		if err != nil {
			return err
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	}
}

func main() {
	target := os.Getenv("GATEWAY_UPSTREAM")
	if target == "" {
		target = "http://127.0.0.1:9000"
	}
	upstream, err := url.Parse(target)
	if err != nil {
		log.Fatal("invalid GATEWAY_UPSTREAM URL")
	}
	handler, err := gateway.NewHandler(upstream, os.Getenv("GATEWAY_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}
	server := newHTTPServer("127.0.0.1:8080", handler)
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatal("gateway could not start listener")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Println("Gateway listening on 127.0.0.1:8080")
	if err := serveUntilStopped(ctx, server, listener, 65*time.Second); err != nil {
		log.Fatal("gateway stopped with an error")
	}
}
