package websession

import (
	"os"
	"strings"
	"testing"
	"time"
)

// phpRedisSession has the redis session driver of Laravel in $s, with the id $in[1].
const phpRedisSession = `$app = new Illuminate\Foundation\Application('/tmp');
$u = parse_url($in[0]);
$redis = new Illuminate\Redis\RedisManager($app, 'phpredis', ['options' => ['prefix' => 'app_database_'], 'default' => ['host' => $u['host'], 'port' => $u['port'], 'database' => trim($u['path'], '/')]]);
$cache = new Illuminate\Cache\Repository(new Illuminate\Cache\RedisStore($redis, 'app_cache_', 'default'));
$e = new Illuminate\Encryption\Encrypter(base64_decode('MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY='), 'aes-256-cbc');
$s = new Illuminate\Session\EncryptedStore('x', new Illuminate\Session\CacheBasedSessionHandler($cache, 60), $e); $s->setId($in[1]); $s->start(); `

func redisStore(t *testing.T) (*Store, string) {
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("requires disposable Redis")
	}
	t.Setenv("SESSION_DRIVER", "redis")
	t.Setenv("COOLIFY_QUEUE_URL", url)
	t.Setenv("REDIS_PREFIX", "app_database_")
	t.Setenv("CACHE_PREFIX", "app_cache_")
	st, _ := testStore(t)
	var err error
	if st.Redis, err = RedisFromEnv(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Redis.Client.Close() })
	return st, url
}

func signIn(t *testing.T, st *Store, user int64) *Session {
	t.Helper()
	s, err := st.Load(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	s.Put(LoginKey, user)
	if err := st.Save(t.Context(), s, Visitor{}); err != nil {
		t.Fatal(err)
	}
	return s
}

func signedIn(t *testing.T, st *Store, id string) bool {
	t.Helper()
	s, err := st.Load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Has(LoginKey)
}

func TestRedisSessionsStayValidBetweenPHPAndGo(t *testing.T) {
	st, url := redisStore(t)
	id := strings.Repeat("p", 40)
	php(t, phpRedisSession+`$s->put('`+LoginKey+`', 7); $s->save();`, []string{url, id})
	s, err := st.Load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if user, _ := s.Int(LoginKey); user != 7 {
		t.Fatalf("Go read the user %d", user)
	}
	s.Put("from", "go")
	if err := st.Save(t.Context(), s, Visitor{}); err != nil {
		t.Fatal(err)
	}
	if got := php(t, phpRedisSession+`echo $s->get('`+LoginKey+`').$s->get('from');`, []string{url, id}); string(got) != "7go" {
		t.Fatalf("PHP read %q", got)
	}
	if ttl := st.Redis.Client.TTL(t.Context(), st.Redis.Prefix+id).Val(); ttl <= 0 || ttl > time.Hour {
		t.Fatalf("the session lives for %s", ttl)
	}
	if err := st.Redis.DestroyUsers(t.Context(), st.Crypt, 7); err != nil {
		t.Fatal(err)
	}
	if got := php(t, phpRedisSession+`echo $s->get('`+LoginKey+`') ?? 'guest';`, []string{url, id}); string(got) != "guest" {
		t.Fatalf("PHP still has the user %q", got)
	}
}

func TestRedisSignsOutOnlyTheUser(t *testing.T) {
	st, _ := redisStore(t)
	first, second, other := signIn(t, st, 1), signIn(t, st, 1), signIn(t, st, 2)
	// Cache values with a key of the same length.
	number, list := st.Redis.Prefix+strings.Repeat("n", 40), st.Redis.Prefix+strings.Repeat("l", 40)
	st.Redis.Client.Set(t.Context(), number, 5, time.Minute)
	st.Redis.Client.RPush(t.Context(), list, "x")
	t.Cleanup(func() { st.Redis.Client.Del(t.Context(), number, list) })
	if err := st.Redis.DestroyUsers(t.Context(), st.Crypt, 1); err != nil {
		t.Fatal(err)
	}
	if signedIn(t, st, first.ID()) || signedIn(t, st, second.ID()) || !signedIn(t, st, other.ID()) {
		t.Fatal("only the sessions of the user must end")
	}
	if n := st.Redis.Client.Exists(t.Context(), number, list).Val(); n != 2 {
		t.Fatal("other cache values must stay")
	}
	// A request that was open during the sign-out saves its session at the end.
	if err := st.Save(t.Context(), first, Visitor{}); err != nil {
		t.Fatal(err)
	}
	if signedIn(t, st, first.ID()) {
		t.Fatal("a late request brought the session back")
	}
	old := other.ID()
	other.Regenerate()
	if err := st.Save(t.Context(), other, Visitor{}); err != nil {
		t.Fatal(err)
	}
	if signedIn(t, st, old) || !signedIn(t, st, other.ID()) {
		t.Fatal("a new id must replace the old one")
	}
}
