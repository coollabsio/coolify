package backupstorage

import (
	"context"
	"errors"
	"html"
	"slices"

	"app/internal/outbound"
)

const (
	downloadPrefix = "coolify-file-downloads"
	uploadPrefix   = "coolify-uploads"
)

// RequirePrivateBucket is FileDownloadStorageService::ensureBucketIsPrivate(): download links are only safe while nobody can
// list the objects of the bucket.
func RequirePrivateBucket(ctx context.Context, client *outbound.Client, s *Storage) error {
	if s.InternalEndpoint() {
		return errors.New(`"` + s.Name + `" uses an internal Docker host name. Your servers and browsers cannot reach it. Use an S3 endpoint with a public or LAN address.`)
	}
	anonymous := s.Storage
	anonymous.Anonymous = true
	_, err := client.S3(ctx, anonymous, "ListObjectsV2", "", []outbound.Pair{{Name: "list-type", Value: "2"}, {Name: "prefix", Value: downloadPrefix + "/"}, {Name: "max-keys", Value: "1"}}, nil)
	var refused *outbound.S3Error
	if errors.As(err, &refused) {
		return nil
	}
	if err != nil {
		return errors.New(`Could not connect to "` + s.Name + `". Check the endpoint. Your servers and browsers must reach it too. Error: ` + err.Error())
	}
	return errors.New(`Bucket "` + s.Bucket + `" allows anonymous listing. Make the bucket private before you use it for file downloads.`)
}

func named(id string) func(outbound.BucketRule) bool {
	return func(rule outbound.BucketRule) bool { return rule.ID == id }
}

func expiry(name string) string {
	return "<ID>" + name + "</ID><Filter><Prefix>" + name + "/</Prefix></Filter><Status>Enabled</Status><Expiration><Days>1</Days></Expiration>"
}

// AddDownloadRule is FileDownloadStorageService::ensureLifecycleRule(): the bucket deletes forgotten downloads after a day.
func AddDownloadRule(ctx context.Context, client *outbound.Client, s *Storage) error {
	if err := client.SetBucketRule(ctx, s.Storage, outbound.LifecycleRules, named(downloadPrefix), expiry(downloadPrefix)); err != nil {
		return errors.New(`Could not add the auto-delete lifecycle rule to bucket "` + s.Bucket + `". The S3 provider must support lifecycle rules, and the key must be allowed to change them. Error: ` + err.Error())
	}
	return nil
}

// PrepareUploads is UploadStorageService::prepareBucket(). It returns the rules that the admin must add.
func PrepareUploads(ctx context.Context, client *outbound.Client, s *Storage, origin string) (problems []string) {
	own := func(rule outbound.BucketRule) bool {
		return rule.ID == uploadPrefix ||
			slices.Equal(rule.AllowedOrigins, []string{origin}) && slices.Equal(rule.AllowedMethods, []string{"PUT"}) && slices.Equal(rule.AllowedHeaders, []string{"*"})
	}
	rule := "<ID>" + uploadPrefix + "</ID><AllowedOrigin>" + html.EscapeString(origin) + "</AllowedOrigin><AllowedMethod>PUT</AllowedMethod><AllowedHeader>*</AllowedHeader><MaxAgeSeconds>3600</MaxAgeSeconds>"
	if err := client.SetBucketRule(ctx, s.Storage, outbound.CORSRules, own, rule); err != nil {
		problems = append(problems, `Coolify could not add the CORS rule to bucket "`+s.Bucket+`". Add a rule that allows PUT from `+origin+` in the settings of your S3 provider. Error: `+err.Error())
	}
	rule = expiry(uploadPrefix) + "<AbortIncompleteMultipartUpload><DaysAfterInitiation>1</DaysAfterInitiation></AbortIncompleteMultipartUpload>"
	if err := client.SetBucketRule(ctx, s.Storage, outbound.LifecycleRules, named(uploadPrefix), rule); err != nil {
		problems = append(problems, `Coolify could not add the auto-delete lifecycle rule to bucket "`+s.Bucket+`". Coolify still deletes the uploads itself. Error: `+err.Error())
	}
	return problems
}
