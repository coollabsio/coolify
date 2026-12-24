package apiwrite

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"
)

const (
	maxForm      = 256 << 20 // post_max_size and upload_max_filesize of the image
	maxFormField = 1 << 20
	formTime     = 30 * time.Minute
)

// File is an uploaded file in a temporary file. The handler can move it away.
type File struct {
	Path string
	Size int64
	// Name is the file name that the client sent.
	Name string
}

// Form is $request->all() of a multipart request, and its files. A file is
// streamed into the directory. Call done when the handler ends. Any other
// request gives its JSON fields.
func (c *Call) Form(directory string) (in Input, files map[string]File, done func(), err error) {
	files = map[string]File{}
	done = func() {
		for _, file := range files {
			_ = os.Remove(file.Path)
		}
	}
	if kind, _, _ := mime.ParseMediaType(c.R.Header.Get("Content-Type")); kind != "multipart/form-data" {
		in, err = c.All()
		return in, files, done, err
	}
	tooLarge := FailMessage(http.StatusRequestEntityTooLarge, "The POST data is too large.")
	if c.R.ContentLength > maxForm {
		return in, files, done, tooLarge
	}
	// The limits of the server fit short JSON requests. A test recorder has none.
	_ = http.NewResponseController(c.w).SetReadDeadline(time.Now().Add(formTime))
	c.SlowReply(formTime)
	c.R.Body = http.MaxBytesReader(c.w, c.R.Body, maxForm)
	fields := M()
	if err = c.readForm(directory, fields, files); err != nil {
		done()
		if errors.As(err, new(*http.MaxBytesError)) {
			err = tooLarge
		}
		return in, files, done, err
	}
	in, err = c.merge(fields)
	return in, files, done, err
}

func (c *Call) readForm(directory string, fields *Map, files map[string]File) error {
	parts, err := c.R.MultipartReader()
	if err != nil {
		return invalidRequest("Invalid request.")
	}
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return formError(err)
		}
		name := part.FormName()
		_, attributes, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if _, isFile := attributes["filename"]; !isFile {
			value, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			if err != nil {
				return formError(err)
			}
			if len(value) > maxFormField {
				return invalidRequest("Invalid request.")
			}
			fields.Set(name, string(value))
			continue
		}
		if attributes["filename"] == "" {
			continue
		}
		if old, ok := files[name]; ok {
			_ = os.Remove(old.Path)
		}
		target, err := os.CreateTemp(directory, "upload-*")
		if err != nil {
			return err
		}
		files[name] = File{Path: target.Name()}
		size, err := io.Copy(target, part)
		if err = errors.Join(err, target.Close()); err != nil {
			return formError(err)
		}
		files[name] = File{Path: target.Name(), Size: size, Name: attributes["filename"]}
	}
}

// formError hides a broken body behind a 400, and keeps the error of the size limit.
func formError(err error) error {
	if errors.As(err, new(*http.MaxBytesError)) || errors.As(err, new(*os.PathError)) {
		return err
	}
	return invalidRequest("Invalid request.")
}
