package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const MaxJSONResponse = 16 << 20

type Client struct {
	base string
	http *http.Client
}

func NewClient(base string, timeout time.Duration) (Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Client{}, fmt.Errorf("invalid service URL %q", base)
	}
	return Client{
		base: strings.TrimRight(u.String(), "/"),
		http: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type StatusError struct {
	Status int
	Code   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("upstream HTTP %d", e.Status) }

func HasStatus(err error, status int) bool {
	var response *StatusError
	return errors.As(err, &response) && response.Status == status
}

func (c Client) Do(ctx context.Context, method, endpoint, contentType string, body io.Reader, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+endpoint, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if requestID := RequestID(ctx); requestID != "" {
		req.Header.Set("X-Request-ID", requestID)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &StatusError{Status: resp.StatusCode}
		var problem Problem
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&problem) == nil {
			failure.Code = problem.Code
		}
		return nil, failure
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("upstream response exceeds size limit")
	}
	return data, nil
}
