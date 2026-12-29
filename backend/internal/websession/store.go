package websession

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/phpserialize"
	"go.laravel.com/crypt"
)

// ErrUnreadable means that Go cannot keep this session intact. Let PHP serve the request and write nothing.
var ErrUnreadable = errors.New("websession: PHP stored a value that Go cannot keep")

// Store is the "database" session driver with encryption, the default of a production installation, or the "redis" driver
// when Redis is set.
type Store struct {
	DB       *sql.DB
	Redis    *Redis
	Crypt    *crypt.Encrypter
	Lifetime time.Duration
	Now      func() time.Time
}

// Visitor is the request data that PHP keeps next to the payload.
type Visitor struct {
	User          *int64
	IP, UserAgent string
}

func (st *Store) read(ctx context.Context, id string) (data *Value, exists bool, err error) {
	if st.Redis != nil {
		return st.Redis.read(ctx, st.Crypt, id)
	}
	var payload string
	var active int64
	err = st.DB.QueryRowContext(ctx, `SELECT payload,last_activity FROM sessions WHERE id=$1`, id).Scan(&payload, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return List(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read session: %w", err)
	}
	if active < st.Now().Add(-st.Lifetime).Unix() {
		return List(), true, nil
	}
	data, err = st.decode(payload)
	return data, true, err
}

func (st *Store) decode(payload string) (*Value, error) {
	if payload == "" {
		return List(), nil
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return List(), nil
	}
	return open(st.Crypt, string(raw))
}

func open(e *crypt.Encrypter, payload string) (*Value, error) {
	// PHP starts an empty session when no key opens the payload.
	text, err := e.DecryptString(payload)
	if err != nil {
		return List(), nil
	}
	outer, err := phpserialize.ParseInert(text)
	if err != nil {
		return nil, ErrUnreadable
	}
	inner, ok := outer.Str()
	if !ok {
		return nil, ErrUnreadable
	}
	data, err := phpserialize.ParseInert(inner)
	if err != nil || data.Kind() != phpserialize.Array {
		return nil, ErrUnreadable
	}
	return data, nil
}

func (st *Store) seal(data *Value) string {
	return st.Crypt.EncryptString(phpserialize.Text(data.Encode()).Encode())
}

func (st *Store) encode(data *Value) string {
	return base64.StdEncoding.EncodeToString([]byte(st.seal(data)))
}

// Load opens the session of a cookie. An invalid or empty id starts a new session.
func (st *Store) Load(ctx context.Context, id string) (*Session, error) {
	s := newSession(id)
	if s.id == id {
		var err error
		if s.data, s.exists, err = st.read(ctx, id); err != nil {
			return nil, err
		}
	}
	if !s.Has("_token") {
		s.RegenerateToken()
	}
	return s, nil
}

func (st *Store) storedTeam(ctx context.Context, id string) (*Value, error) {
	data, _, err := st.read(ctx, id)
	if err != nil {
		return nil, err
	}
	return data.Get(teamKey), nil
}

// KeepConcurrentTeam takes over a team switch of another request. PHP writes the whole payload at the end of every
// request, so without this a slow request writes the previous team back.
func (st *Store) KeepConcurrentTeam(ctx context.Context, s *Session, atStart int64, hadTeam bool) error {
	if id, ok := s.TeamID(); id != atStart || ok != hadTeam {
		return nil
	}
	stored, err := st.storedTeam(ctx, s.id)
	if err != nil {
		return err
	}
	if id, ok := teamID(stored); ok && (id != atStart || !hadTeam) {
		s.data.Set(teamKey, stored)
	}
	return nil
}

// Save ages the flash data and writes the session. A row that a logout deleted during the request stays deleted.
func (st *Store) Save(ctx context.Context, s *Session, v Visitor) error {
	s.age()
	if st.Redis != nil {
		if err := st.Redis.save(ctx, s, st.seal(s.data), st.Lifetime); err != nil {
			return err
		}
		s.exists, s.drop = true, nil
		return nil
	}
	payload := st.encode(s.data)
	agent := strings.ReplaceAll(strings.ToValidUTF8(v.UserAgent, "?"), "\x00", "")
	if utf8.RuneCountInString(agent) > 500 {
		agent = string([]rune(agent)[:500])
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	defer tx.Rollback()
	for _, id := range s.drop {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id=$1`, id); err != nil {
			return fmt.Errorf("delete session: %w", err)
		}
	}
	query := `UPDATE sessions SET user_id=$2,ip_address=$3,user_agent=$4,payload=$5,last_activity=$6 WHERE id=$1`
	if !s.exists {
		query = `INSERT INTO sessions(id,user_id,ip_address,user_agent,payload,last_activity) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET user_id=$2,ip_address=$3,user_agent=$4,payload=$5,last_activity=$6`
	}
	if _, err := tx.ExecContext(ctx, query, s.id, v.User, v.IP, agent, payload, st.Now().Unix()); err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	s.exists, s.drop = true, nil
	return nil
}

// DestroyUser signs a user out everywhere. PHP does this after each password change.
func (st *Store) DestroyUser(ctx context.Context, user int64) error {
	if st.Redis != nil {
		return st.Redis.DestroyUsers(ctx, st.Crypt, user)
	}
	_, err := st.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, user)
	return err
}

// Collect deletes expired rows in 2 of 100 calls, as the PHP session lottery does.
func (st *Store) Collect(ctx context.Context) error {
	if st.Redis != nil || rand.IntN(100) >= 2 {
		return nil
	}
	_, err := st.DB.ExecContext(ctx, `DELETE FROM sessions WHERE last_activity<=$1`, st.Now().Add(-st.Lifetime).Unix())
	return err
}
