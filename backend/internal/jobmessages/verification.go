package jobmessages

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/jobqueue"
	"github.com/jackc/pgx/v5"
	"go.laravel.com/crypt"
	"go.laravel.com/urls"
)

type verificationMail struct {
	recipient, subject, view, link string
	expires                        time.Time
}

// Build the email using the configured instance origin only. The queue
// simulation accepts synthetic identities and never sends or stores links.
func verification(userID int64, email, origin, key string, now time.Time, minutes int) (verificationMail, error) {
	origin = strings.TrimRight(origin, "/")
	if origin != "https://coolify.example.com" || !strings.HasSuffix(email, "@example.com") || userID < 0 || minutes < 1 || minutes > 1440 {
		return verificationMail{}, errors.New("invalid verification fixture")
	}
	generator := urls.Generator{Root: origin, Key: key}
	path := fmt.Sprintf("/email/verify/%d/%x", userID, sha256.Sum256([]byte(email)))
	expires := now.Add(time.Duration(minutes) * time.Minute)
	link, err := generator.TemporarySignedURLUntil(path, expires, nil)
	if err != nil {
		return verificationMail{}, err
	}
	return verificationMail{email, "Coolify: Verify your email.", "emails.email-verification", link, expires}, nil
}

func SendVerificationEmailJob(ctx context.Context, tx pgx.Tx, payload json.RawMessage) error {
	var input struct {
		UserID *int64 `json:"user_id"`
	}
	if jsonv2.Unmarshal(payload, &input, jsonv2.RejectUnknownMembers(true)) != nil || input.UserID == nil || *input.UserID < 0 || jobqueue.JobID(ctx) == 0 {
		return errors.New("invalid verification reference")
	}
	var email, origin string
	var minutes int
	if err := tx.QueryRow(ctx, `SELECT email,instance_url,expiry_minutes FROM jobmessages_users WHERE id=$1 FOR SHARE`, *input.UserID).Scan(&email, &origin, &minutes); err != nil {
		return errors.New("verification fixture unavailable")
	}
	// A one-use fixture key prevents test links from being valid on any instance.
	mail, err := verification(*input.UserID, email, origin, crypt.GenerateKey(crypt.AES256CBC), jobqueue.Now(ctx), minutes)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO jobmessages_verifications(job_id,user_id,subject,mail_view,expires_at)
VALUES ($1,$2,$3,$4,$5)`, jobqueue.JobID(ctx), *input.UserID, mail.subject, mail.view, mail.expires)
	return err
}
