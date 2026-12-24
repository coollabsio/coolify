package webauth

import (
	"io"
	"net/http"
	"strconv"
	"time"
)

// streamTime is the time for one download: the largest backup over a slow line. The server allows much less for a page.
const streamTime = 12 * time.Hour

// Download is response()->stream() for a file. size is -1 when it is unknown. disposition is the Content-Disposition
// header. write must stop when the browser is gone: its writer then returns an error.
func Download(kind, disposition string, size int64, write func(io.Writer) error) *Response {
	r := &Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {kind}, "Cache-Control": {"no-cache, private"}, "Content-Disposition": {disposition}}, Stream: write}
	if size >= 0 {
		r.Header.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	return r
}

func (r *Response) allowTime(w http.ResponseWriter) {
	// A test recorder has no deadlines.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(streamTime))
}

// copyTo closes the connection when the stream fails, so that the browser does not keep a part of a file as the whole.
func (r *Response) copyTo(w http.ResponseWriter) {
	if err := r.Stream(flushing{w, http.NewResponseController(w)}); err != nil {
		logError("stream a download", err)
		panic(http.ErrAbortHandler)
	}
}

type flushing struct {
	http.ResponseWriter
	control *http.ResponseController
}

func (f flushing) Write(p []byte) (int, error) {
	n, err := f.ResponseWriter.Write(p)
	if err == nil {
		_ = f.control.Flush()
	}
	return n, err
}
