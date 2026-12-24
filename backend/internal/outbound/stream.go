package outbound

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// stream sends the body of a successful answer to the sink. A failure after the first byte is no *ConnectionError, so the
// request is not sent again.
func stream(ctx context.Context, client *http.Client, req Request, m *message, stall time.Duration) (*Response, error) {
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(stall, cancel)
	defer timer.Stop()
	request, err := http.NewRequestWithContext(ctx, m.method, m.url.String(), bytes.NewReader(m.body))
	if err != nil {
		return nil, errors.New("invalid request")
	}
	request.Header = m.header.Clone()
	response, err := client.Do(request)
	if err != nil {
		if parent.Err() == nil && ctx.Err() != nil {
			err = &url.Error{Op: m.method, Err: context.DeadlineExceeded}
		}
		return nil, connectionError(parent, err, m.url, stall, true)
	}
	defer response.Body.Close()
	_, reason, _ := strings.Cut(response.Status, " ")
	answer := &Response{Status: response.StatusCode, Header: response.Header, Reason: cmp.Or(reason, http.StatusText(response.StatusCode))}
	if !answer.Successful() {
		return answer, nil
	}
	buffer, sent := make([]byte, 64<<10), int64(0)
	for {
		timer.Reset(stall)
		n, err := response.Body.Read(buffer)
		// A slow browser does not count as a server that sends nothing.
		timer.Stop()
		if sent += int64(n); sent > req.MaxBytes {
			return nil, fmt.Errorf("the response of %s is larger than %d bytes", RedactURL(m.url.String()), req.MaxBytes)
		}
		if n > 0 {
			if _, err := req.Sink.Write(buffer[:n]); err != nil {
				return nil, err
			}
		}
		if err == io.EOF {
			return answer, nil
		}
		if err != nil {
			return nil, cmp.Or(parent.Err(), fmt.Errorf("the response of %s stopped after %d bytes", RedactURL(m.url.String()), sent))
		}
	}
}
