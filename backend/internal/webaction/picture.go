package webaction

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/pictures"
	"app/internal/webauth"
)

const PictureLimit = 32 << 20

func Upload(c *webauth.Context, field string) *apiwrite.File {
	file, ok := c.Files[field]
	if !ok {
		return nil
	}
	return &apiwrite.File{Path: file.Path, Size: file.Size, Name: file.Name}
}

// Picture answers the avatar or icon of a record that the user may see.
func Picture(c *webauth.Context, kind, field string, id int64) (*webauth.Response, error) {
	var contents []byte
	err := c.Write(func(u *apiwrite.Unit) error {
		list, err := u.List(kind, "id", "id=$1", id)
		if err == nil && len(list) > 0 {
			contents, err = pictures.Contents(u, list[0], field)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if contents == nil {
		return nil, webauth.NotFound
	}
	return &webauth.Response{Status: http.StatusOK, Body: contents, Header: http.Header{
		"Content-Type": {"image/jpeg"}, "Cache-Control": {"immutable, max-age=31536000, private"}}}, nil
}
