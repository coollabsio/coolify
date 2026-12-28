package credentials

import (
	"encoding/json"
	"net/http"

	"app/internal/apipage"
)

func replyFirst(w http.ResponseWriter, kind string, items []json.RawMessage) {
	if len(items) == 0 {
		apipage.Message(w, 404, kind+" not found.")
	} else {
		apipage.Write(w, 200, items[0])
	}
}
