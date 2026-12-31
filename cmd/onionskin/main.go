// Command onionskin puts folders in order and shows every change beforehand.
// It runs on a person's own computer and shows its pages in the browser.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/example"
	"github.com/imranbru99/openwork-alternative-source-code/internal/home"
	"github.com/imranbru99/openwork-alternative-source-code/internal/local"
)

type running struct {
	Host string `json:"host"`
	Door string `json:"door"`
}

func main() {
	port := flag.String("port", "0", "port on this computer, 0 for a free one")
	quiet := flag.Bool("no-browser", false, "only print the address")
	try := flag.String("example", "", "write a folder with invented files to this place, to try the program with, and end")
	flag.Usage = func() {
		_, _ = fmt.Fprint(flag.CommandLine.Output(), "Onionskin puts folders in order and shows every change beforehand.\n\nStart it without anything else, and its page opens in your browser.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *try != "" {
		if err := example.Write(*try); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "onionskin:", err)
			os.Exit(1)
		}
		fmt.Println("The example is in " + *try + ". Start onionskin and choose this folder.")
		return
	}
	if err := start(*port, *quiet); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "onionskin:", err)
		os.Exit(1)
	}
}

func start(port string, quiet bool) error {
	h, err := home.Open()
	if err != nil {
		return err
	}
	release, ok, err := h.Only()
	if err != nil {
		return err
	}
	if !ok { // it runs already: ask that one for an address
		u, err := again(h)
		if err != nil {
			return err
		}
		show(u, quiet, "Onionskin is open already.")
		return nil
	}
	defer release()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	l, err := local.Listen(port)
	if err != nil {
		return fmt.Errorf("port %s cannot be used: %w", port, err)
	}
	s, err := local.New(ctx, h, l.Addr().String())
	if err != nil {
		return err
	}
	if err := h.Save("running.json", running{s.Host, s.Door()}); err != nil {
		return err
	}
	defer func() { _ = os.Remove(h.Path("running.json")) }()
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv.Shutdown(c) != nil {
			_ = srv.Close()
		}
	}()
	s.Begin()
	show(s.Key(), quiet, "Onionskin is open. Leave this window open while you work, and press Ctrl+C to end it.")
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func again(h *home.Home) (string, error) {
	for range 20 {
		var r running
		if err := h.Load("running.json", &r); err == nil && r.Host != "" {
			rq, err := http.NewRequest(http.MethodPost, "http://"+r.Host+"/key", nil)
			if err != nil {
				return "", err
			}
			rq.Header.Set("X-Door", r.Door)
			if rs, err := (&http.Client{Timeout: 3 * time.Second}).Do(rq); err == nil {
				b, _ := io.ReadAll(io.LimitReader(rs.Body, 1000))
				_ = rs.Body.Close()
				if u := string(b); rs.StatusCode == 200 && strings.HasPrefix(u, "http://"+r.Host+"/") {
					return u, nil
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return "", errors.New("it runs already but does not answer; end it first")
}

func show(u string, quiet bool, say string) {
	fmt.Println(say)
	fmt.Println("Address, valid once and for five minutes: " + u)
	if quiet {
		return
	}
	c := exec.Command("xdg-open", u)
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", u)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	}
	if c.Start() == nil {
		go func() { _ = c.Wait() }()
	}
}
