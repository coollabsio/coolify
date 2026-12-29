package realtime

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) routes() {
	s.mux.HandleFunc("GET /app/{key}", s.connect)
	s.mux.HandleFunc("GET /up", func(w http.ResponseWriter, _ *http.Request) { respond(w, 200, map[string]string{"health": "OK"}) })
	s.mux.HandleFunc("POST /apps/{app}/events", s.signedRequest(s.events))
	s.mux.HandleFunc("POST /apps/{app}/batch_events", s.signedRequest(s.batch))
	s.mux.HandleFunc("GET /apps/{app}/connections", s.signedRequest(s.countConnections))
	s.mux.HandleFunc("GET /apps/{app}/channels", s.signedRequest(s.listChannels))
	s.mux.HandleFunc("GET /apps/{app}/channels/{channel}", s.signedRequest(s.showChannel))
	s.mux.HandleFunc("GET /apps/{app}/channels/{channel}/users", s.signedRequest(s.channelUsers))
	s.mux.HandleFunc("POST /apps/{app}/users/{user}/terminate_connections", s.signedRequest(s.terminate))
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, marshal(body))
}

func (s *Server) signedRequest(next func(http.ResponseWriter, *http.Request, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if app := r.PathValue("app"); app != s.config.AppID {
			http.Error(w, "No matching application for ID ["+app+"].", http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
		if errors.As(err, new(*http.MaxBytesError)) {
			http.Error(w, "Payload too large.", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(w, "Bad request.", http.StatusBadRequest)
			return
		}
		if !s.validSignature(r, body) {
			http.Error(w, "Authentication signature invalid.", http.StatusUnauthorized)
			return
		}
		next(w, r, body)
	}
}

// validSignature checks the signature over the method, the path, the sorted query without URL escapes, and the MD5 sum of
// the body.
func (s *Server) validSignature(r *http.Request, body []byte) bool {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	signature := query.Get("auth_signature")
	query.Del("auth_signature")
	query.Del("body_md5")
	if len(body) > 0 {
		sum := md5.Sum(body)
		query.Set("body_md5", hex.EncodeToString(sum[:]))
	}
	var pairs []string
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if len(query[name]) != 1 {
			return false // The signature does not tell which value counts.
		}
		pairs = append(pairs, name+"="+query[name][0])
	}
	expected := s.sign(r.Method + "\n" + r.URL.EscapedPath() + "\n" + strings.Join(pairs, "&"))
	timestamp, err := strconv.ParseInt(query.Get("auth_timestamp"), 10, 64)
	return hmac.Equal([]byte(expected), []byte(signature)) && err == nil && time.Since(time.Unix(timestamp, 0)).Abs() <= signatureTolerance
}

type publication struct {
	Name     string   `json:"name"`
	Data     string   `json:"data"`
	Channel  string   `json:"channel"`
	Channels []string `json:"channels"`
	SocketID string   `json:"socket_id"`
	Info     *string  `json:"info"`
}

func (p publication) targets() []string {
	if p.Channels == nil && p.Channel != "" {
		return []string{p.Channel}
	}
	return p.Channels
}

// valid sends the answer for a publication without a required field.
func (p publication) valid(w http.ResponseWriter) bool {
	missing := map[string][]string{}
	if p.Name == "" {
		missing["name"] = []string{"The name field is required."}
	}
	if p.Data == "" {
		missing["data"] = []string{"The data field is required."}
	}
	if len(p.targets()) == 0 {
		missing["channel"] = []string{"The channel field is required when channels is not present."}
	}
	if len(missing) > 0 {
		respond(w, http.StatusUnprocessableEntity, missing)
	}
	return len(missing) == 0
}

func (s *Server) publish(p publication) {
	for _, channel := range p.targets() {
		s.broadcast(channel, p.SocketID, message{Event: p.Name, Data: p.Data})
	}
}

func decode(w http.ResponseWriter, body []byte, value any) bool {
	if err := json.Unmarshal(body, value); err != nil {
		respond(w, http.StatusUnprocessableEntity, map[string]string{"message": "The body is not valid."})
		return false
	}
	return true
}

func (s *Server) events(w http.ResponseWriter, _ *http.Request, body []byte) {
	var p publication
	if !decode(w, body, &p) || !p.valid(w) {
		return
	}
	s.publish(p)
	if p.Info == nil {
		respond(w, 200, struct{}{})
		return
	}
	channels := map[string]any{}
	for _, channel := range p.targets() {
		channels[channel] = s.info(channel, *p.Info)
	}
	respond(w, 200, map[string]any{"channels": channels})
}

func (s *Server) batch(w http.ResponseWriter, _ *http.Request, body []byte) {
	var request struct {
		Batch []publication `json:"batch"`
	}
	if !decode(w, body, &request) {
		return
	}
	if len(request.Batch) == 0 {
		respond(w, http.StatusUnprocessableEntity, map[string][]string{"batch": {"The batch field is required."}})
		return
	}
	for _, p := range request.Batch {
		if !p.valid(w) {
			return
		}
	}
	infos, wanted := make([]any, len(request.Batch)), false
	for i, p := range request.Batch {
		s.publish(p)
		infos[i] = struct{}{}
		if p.Info != nil {
			infos[i], wanted = s.info(p.targets()[0], *p.Info), true
		}
	}
	if !wanted {
		respond(w, 200, map[string]any{"batch": struct{}{}})
		return
	}
	respond(w, 200, map[string]any{"batch": infos})
}

// info gives the wanted attributes of a channel. user_count exists only for presence channels.
func (s *Server) info(channel, wanted string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := len(s.channels[channel])
	result := map[string]any{}
	for name := range strings.SplitSeq(wanted, ",") {
		switch {
		case name == "occupied":
			result[name] = count > 0
		case name == "subscription_count" && count > 0:
			result[name] = count
		}
	}
	return result
}

// countConnections counts the connections with a channel, like Reverb.
func (s *Server) countConnections(w http.ResponseWriter, _ *http.Request, _ []byte) {
	s.mu.Lock()
	count := 0
	for c := range s.connections {
		if len(c.channels) > 0 {
			count++
		}
	}
	s.mu.Unlock()
	respond(w, 200, map[string]int{"connections": count})
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request, _ []byte) {
	s.mu.Lock()
	names := slices.Collect(maps.Keys(s.channels))
	s.mu.Unlock()
	channels := map[string]any{}
	for _, name := range names {
		if strings.HasPrefix(name, r.URL.Query().Get("filter_by_prefix")) {
			channels[name] = s.info(name, r.URL.Query().Get("info"))
		}
	}
	if len(channels) == 0 {
		respond(w, 200, map[string]any{"channels": []string{}}) // PHP encodes an empty array as a list.
		return
	}
	respond(w, 200, map[string]any{"channels": channels})
}

func (s *Server) showChannel(w http.ResponseWriter, r *http.Request, _ []byte) {
	respond(w, 200, s.info(r.PathValue("channel"), r.URL.Query().Get("info")+",occupied"))
}

// channelUsers works only for presence channels, which this server does not have.
func (s *Server) channelUsers(w http.ResponseWriter, r *http.Request, _ []byte) {
	s.mu.Lock()
	_, found := s.channels[r.PathValue("channel")]
	s.mu.Unlock()
	if !found {
		respond(w, http.StatusNotFound, struct{}{})
		return
	}
	respond(w, http.StatusBadRequest, struct{}{})
}

func (s *Server) terminate(w http.ResponseWriter, r *http.Request, _ []byte) {
	user := r.PathValue("user")
	s.mu.Lock()
	for c := range s.connections {
		for _, id := range c.channels {
			if id == user {
				s.finish(c, 0)
				break
			}
		}
	}
	s.mu.Unlock()
	respond(w, 200, struct{}{})
}
