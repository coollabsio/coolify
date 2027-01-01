package outbound

import (
	"testing"
	"time"
)

// The URLs come from createPresignedRequest() of the AWS SDK for PHP.
func TestPresignURL(t *testing.T) {
	storage := Storage{Endpoint: "https://storage.example.com:8443/storage/v1/s3", Region: "eu-central-1", Bucket: "my-bucket", Key: "AKID", Secret: "SECRET/KEY", PathStyle: true}
	hosted := Storage{Endpoint: "http://storage.example.com", Region: "eu-central-1", Bucket: "my-bucket", Key: "AKID", Secret: "SECRET/KEY"}
	for name, tc := range map[string]struct {
		storage     Storage
		method, key string
		query       []Pair
		validFor    time.Duration
		want        string
	}{
		"upload below a path": {storage, "PUT", "/data/a b+c'ü.dmp", nil, time.Hour,
			"https://storage.example.com:8443/storage/v1/s3/my-bucket/data/a%20b%2Bc%27%C3%BC.dmp?X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKID%2F20260304%2Feu-central-1%2Fs3%2Faws4_request&X-Amz-Date=20260304T050607Z&X-Amz-SignedHeaders=host&X-Amz-Expires=3600&X-Amz-Signature=b5ab062310850ddce8a64238fc8ad9f0f61ef8bd6d23df43108b677745429255"},
		"download with a file name": {storage, "GET", "data/x.zip", []Pair{{"response-content-disposition", `attachment; filename="x y.zip"; filename*=UTF-8''x%20y.zip`}}, time.Hour,
			"https://storage.example.com:8443/storage/v1/s3/my-bucket/data/x.zip?response-content-disposition=attachment%3B%20filename%3D%22x%20y.zip%22%3B%20filename%2A%3DUTF-8%27%27x%2520y.zip&X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKID%2F20260304%2Feu-central-1%2Fs3%2Faws4_request&X-Amz-Date=20260304T050607Z&X-Amz-SignedHeaders=host&X-Amz-Expires=3600&X-Amz-Signature=001b90435dd2551290f6e4f01a44ffc146752d0e3bdc6cef1fbe38892c402dfc"},
		"virtual host": {hosted, "PUT", "a/b", nil, 24 * time.Hour,
			"http://my-bucket.storage.example.com/a/b?X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKID%2F20260304%2Feu-central-1%2Fs3%2Faws4_request&X-Amz-Date=20260304T050607Z&X-Amz-SignedHeaders=host&X-Amz-Expires=86400&X-Amz-Signature=7271c6e8ecd5271fc888d94e9b345da9a0e78b698910bd1c349a71792361bb0d"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := PresignURL(tc.storage, tc.method, tc.key, tc.query, tc.validFor, time.Unix(1772600767, 0))
			if err != nil || got != tc.want {
				t.Fatalf("%v\n got %s\nwant %s", err, got, tc.want)
			}
		})
	}
}

// The URLs come from createPresignedRequest() of the AWS SDK for PHP with ContentDisposition.
func TestPresignUpload(t *testing.T) {
	storage := Storage{Endpoint: "https://storage.example.com:8443/storage/v1/s3", Region: "eu-central-1", Bucket: "my-bucket", Key: "AKID", Secret: "SECRET/KEY", PathStyle: true}
	for _, tc := range []struct{ key, disposition, signature string }{
		{"coolify-file-downloads/abc", `attachment; filename="a__b_.txt"; filename*=UTF-8''a%20%22b%C3%BC.txt`, "848dcb91a6452b86a1f12ca5fa82ab2ab5f86619b6ba4f1a8a14be39f1280465"},
		{"x", `attachment;   filename="a"`, "edb082f6b15de03e38d70c1ffd30b116b71b60c227e90232f540a9479660ba10"},
	} {
		got, err := PresignUpload(storage, tc.key, tc.disposition, time.Hour, time.Unix(1772600767, 0))
		want := "https://storage.example.com:8443/storage/v1/s3/my-bucket/" + tc.key + "?X-Amz-Content-Sha256=UNSIGNED-PAYLOAD&X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKID%2F20260304%2Feu-central-1%2Fs3%2Faws4_request&X-Amz-Date=20260304T050607Z&X-Amz-SignedHeaders=content-disposition%3Bhost&X-Amz-Expires=3600&X-Amz-Signature=" + tc.signature
		if err != nil || got != want {
			t.Errorf("%v\n got %s\nwant %s", err, got, want)
		}
	}
}
