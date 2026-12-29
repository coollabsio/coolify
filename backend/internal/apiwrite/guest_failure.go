package apiwrite

import (
	"crypto/sha256"
	"fmt"
	"log"
	"time"
)

// TrustedPublisherFailure is the audit event of a refused ID token. It keeps only
// the first failure for each client, reason, issuer and detail in five minutes.
func (u *Unit) TrustedPublisherFailure(context *Map) error {
	const event = "api.trusted_publisher.token_rejected"
	ip, err := u.clientIP()
	if err != nil {
		return err
	}
	fingerprint, err := Encode([]any{event, String(ip), context.Get("reason"), nil, nil, nil, "", nil, nil, context.Get("issuer"), context.Get("detail")})
	if err != nil {
		return err
	}
	fresh, err := u.Effects.Redis.SetNX(u.Ctx, fmt.Sprintf("%saudit-failure-dedup:%x", u.Effects.Prefix, sha256.Sum256(fingerprint)), "b:1;", 5*time.Minute).Result()
	if err != nil {
		log.Print("cannot read the audit window of a refused ID token")
	} else if !fresh {
		return nil
	}
	return u.Audit(event, context, "warning")
}
