package nodelink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"app/internal/config"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Sentinel downloads an uploaded file with a request of its own, because the stream has a limit for each message (decision 0034).

const (
	uploads       = "app/upload/imports" // Below the storage directory. The server gives no other files.
	offerTime     = time.Hour
	downloadChunk = 1 << 20
)

type offer struct {
	node, path string
	until      time.Time
}

type offers struct {
	mutex sync.Mutex
	files map[string]offer
}

func (o *offers) add(id string, added offer) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if o.files == nil {
		o.files = map[string]offer{}
	}
	for old, file := range o.files {
		if time.Now().After(file.until) {
			delete(o.files, old)
		}
	}
	o.files[id] = added
}

// take ends the offer, so a file is given one time.
func (o *offers) take(id, node string) (path string, found bool) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	file, found := o.files[id]
	if !found || file.node != node || time.Now().After(file.until) {
		return "", false
	}
	delete(o.files, id)
	return file.path, true
}

func (s *Server) Offer(_ context.Context, node, id, path string) error {
	s.offers.add(id, offer{node, path, time.Now().Add(offerTime)})
	return nil
}

// Download gives a file to the Node that it was offered to.
func (s *Server) Download(request *controlv1.DownloadRequest, stream grpc.ServerStreamingServer[controlv1.DownloadChunk]) error {
	sender, err := s.authenticate(stream.Context())
	if err != nil {
		return err
	}
	missing := status.Error(codes.NotFound, "the file does not exist")
	path, found := s.offers.take(request.GetTransferId(), sender.node)
	if !found {
		return missing
	}
	file, err := os.OpenInRoot(filepath.Join(config.Get().Paths.Storage, uploads), path)
	if err != nil {
		return missing
	}
	defer file.Close()
	data := make([]byte, downloadChunk)
	for {
		read, err := io.ReadFull(file, data)
		if read > 0 {
			if err := stream.Send(&controlv1.DownloadChunk{Data: data[:read]}); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return status.Error(codes.Internal, "the file cannot be read")
		}
	}
}

func (s *Server) answerOffer(w http.ResponseWriter, r *http.Request) {
	path, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || !filepath.IsLocal(string(path)) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	_ = s.Offer(r.Context(), r.PathValue("node"), r.PathValue("id"), string(path))
	w.WriteHeader(http.StatusNoContent)
}

func (c *Client) Offer(ctx context.Context, node, id, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://coolify/nodes/"+url.PathEscape(node)+"/files/"+url.PathEscape(id), strings.NewReader(path))
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return errors.New("the Coolify server refused the file")
	}
	return nil
}
