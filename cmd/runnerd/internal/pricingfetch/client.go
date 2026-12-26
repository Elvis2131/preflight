package pricingfetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

var errSilent = errors.New("the server stopped sending")

// Client downloads for as long as something arrives. AmazonEC2's price list has several hundred megabytes, so how long the
// whole of it takes says something about the line, and not about whether it works. It gives up after Silence without a byte.
type Client struct{ Silence time.Duration }

// Get is http.Get with that limit.
func (c Client) Get(url string) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(context.Background())
	silent := time.AfterFunc(c.Silence, func() { cancel(errSilent) })
	end := func() {
		silent.Stop()
		cancel(nil)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		end()
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(context.Cause(ctx), errSilent) {
			err = errSilent
		}
		end()
		return nil, err
	}
	resp.Body = &arriving{ReadCloser: resp.Body, read: func(n int, err error) error {
		if err != nil && errors.Is(context.Cause(ctx), errSilent) {
			return errSilent
		}
		if n > 0 {
			silent.Reset(c.Silence)
		}
		return err
	}, end: end}
	return resp, nil
}

type arriving struct {
	io.ReadCloser
	read func(n int, err error) error
	end  func()
}

func (a *arriving) Read(p []byte) (int, error) {
	n, err := a.ReadCloser.Read(p)
	return n, a.read(n, err)
}

func (a *arriving) Close() error {
	defer a.end()
	return a.ReadCloser.Close()
}
