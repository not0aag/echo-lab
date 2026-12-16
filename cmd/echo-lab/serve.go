package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/not0aag/echo-lab/internal/server"
	"github.com/not0aag/echo-lab/web"
)

func cmdServe(ctx context.Context, args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(errOut)
	addr := fs.String("addr", "127.0.0.1:8321", "loopback address to listen on")
	running := fs.Int("jobs", 1, "jobs that compute at once")
	quiet := fs.Bool("quiet", false, "do not log requests")
	open := fs.Bool("open", false, "open the page in the default browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(errOut, "serve: unexpected argument %q\n", fs.Arg(0))
		return errUsage
	}
	if err := server.CheckAddr(*addr); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	cfg := server.Config{Running: *running, UI: web.Files()}
	if !*quiet {
		cfg.Logger = slog.New(slog.NewTextHandler(out, nil))
	}
	if *open {
		url := "http://" + ln.Addr().String() + "/"
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(out, "could not open a browser (%v); open %s yourself\n", err, url)
		}
	}
	return serve(ctx, ln, cfg, out)
}

// serve answers requests on ln until ctx is cancelled, then shuts down:
// jobs are cancelled, event streams end, and requests in flight get a few
// seconds to finish.
func serve(ctx context.Context, ln net.Listener, cfg server.Config, out io.Writer) error {
	api := server.New(cfg)
	srv := &http.Server{
		Handler:           api,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	srv.RegisterOnShutdown(api.Close)
	fmt.Fprintf(out, "echo-lab is listening on http://%s/\n", ln.Addr())

	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		api.Close()
		return err
	case <-ctx.Done():
	}
	fmt.Fprintln(out, "shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := srv.Shutdown(sctx)
	api.Close() // in case Shutdown timed out before running the hook
	if serr := <-done; !errors.Is(serr, http.ErrServerClosed) {
		return serr
	}
	return err
}

// openBrowser asks the desktop to open url. It returns once the opener has
// started, not when the page has loaded.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
