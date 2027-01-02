package websession

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

func form(t *testing.T, write func(*multipart.Writer)) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	write(w)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/", &body)
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r
}

func addFile(w *multipart.Writer, field, name, content string) {
	part, _ := w.CreateFormFile(field, name)
	_, _ = part.Write([]byte(content))
}

func TestReadUploadKeepsTheFileAndTheFields(t *testing.T) {
	directory := t.TempDir()
	r := form(t, func(w *multipart.Writer) {
		_ = w.WriteField("a[]", " 1 ")
		addFile(w, "avatar", `../..\evil/me.jpg`, "old")
		_ = w.WriteField("a[]", "2")
		addFile(w, "avatar", `C:\pictures\me.jpg`, "picture")
		addFile(w, "empty", "", "")
	})
	input, files, err := ReadUpload(r, directory)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := input["a"].([]any); len(list) != 2 || list[0] != "1" || list[1] != "2" {
		t.Errorf("fields: %v", input)
	}
	file := files["avatar"]
	content, _ := os.ReadFile(file.Path)
	if len(files) != 1 || file.Name != "me.jpg" || file.Size != 7 || string(content) != "picture" {
		t.Errorf("files: %+v with %q", files, content)
	}
	RemoveFiles(files)
	if left, _ := os.ReadDir(directory); len(left) != 0 {
		t.Errorf("%d files are left", len(left))
	}
}

func TestReadUploadTakesAsManyFilesAsPHP(t *testing.T) {
	directory := t.TempDir()
	r := form(t, func(w *multipart.Writer) {
		for i := range 30 {
			addFile(w, "file"+strconv.Itoa(i), "a", "1")
		}
		for range 1100 {
			_ = w.WriteField("a[]", "1")
		}
	})
	input, files, err := ReadUpload(r, directory)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := input["a"].([]any)
	if left, _ := os.ReadDir(directory); len(files) != 20 || len(left) != 20 || files["file19"].Size != 1 || len(list) != 1000 {
		t.Errorf("%d files, %d on the disk, %d values", len(files), len(left), len(list))
	}
}

func TestReadUploadLeavesNoFileAfterAnError(t *testing.T) {
	directory := t.TempDir()
	r := form(t, func(w *multipart.Writer) {
		addFile(w, "one", "one", "1")
		addFile(w, "two", "two", string(make([]byte, 4096)))
	})
	r.Body = http.MaxBytesReader(httptest.NewRecorder(), r.Body, 2048)
	if _, _, err := ReadUpload(r, directory); !errors.Is(err, ErrTooLarge) {
		t.Errorf("error: %v", err)
	}
	if left, _ := os.ReadDir(directory); len(left) != 0 {
		t.Errorf("%d files are left", len(left))
	}
}

func TestReadInputRefusesAFile(t *testing.T) {
	r := form(t, func(w *multipart.Writer) { addFile(w, "avatar", "me.jpg", "picture") })
	if _, err := ReadInput(r); !errors.Is(err, ErrBody) {
		t.Errorf("error: %v", err)
	}
}
