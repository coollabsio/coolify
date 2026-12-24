package dockerconf

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/remote"
	"github.com/redis/go-redis/v9"
)

// Pin is a scanned build of an image that waits for the next start of a resource. See App\Services\ImageScan\ImageStartPin.
type Pin struct{ image, ref, pull string }

var errPins = errors.New("the start pins in the cache cannot be read")

// TakePins is ImageStartPin::take() without a server: it reads the pins of a resource and removes them.
func TakePins(ctx context.Context, cache remote.RedisCache, class string, id int64) ([]Pin, error) {
	key := cache.Prefix + "image-scan:start-pin:" + class + ":" + strconv.FormatInt(id, 10)
	raw, err := cache.Values.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := cache.Values.Del(ctx, key).Err(); err != nil {
		return nil, err
	}
	var pins []Pin
	r := reader{raw}
	err = r.array(func(image string) error {
		pins = append(pins, Pin{image: image})
		p := &pins[len(pins)-1]
		return r.array(func(field string) error {
			value, err := r.text()
			switch field {
			case "ref":
				p.ref = value
			case "pull":
				p.pull = value
			}
			return err
		})
	})
	return pins, err
}

// PullCommands pulls the pinned builds of the images and gives them the configured tag. It is empty without a pin for
// the images. prefix is DockerConfigPrefix.
func PullCommands(pins []Pin, prefix string, images ...string) []string {
	names := map[string]bool{}
	for _, image := range images {
		names[apivulnerabilities.NormalizeImage(image)] = true
	}
	return PullAllCommands(slices.DeleteFunc(slices.Clone(pins), func(pin Pin) bool { return !names[pin.image] }), prefix)
}

// PullAllCommands is ImageStartPin::commands() for a start that runs every pinned image.
func PullAllCommands(pins []Pin, prefix string) []string {
	var commands []string
	for _, pin := range pins {
		pull, ref := remote.Quote(pin.pull), remote.Quote(pin.ref)
		commands = append(commands, "echo "+remote.Quote("Pulling the scanned build of "+pin.ref+"."),
			fmt.Sprintf("%[1]sdocker pull %[2]s && %[1]sdocker tag %[2]s %[3]s || %[1]sdocker pull %[3]s", prefix, pull, ref))
	}
	return commands
}

// DockerConfigPrefix is serverDockerConfigPrefix(): sudo keeps the registry logins of the SSH user.
func DockerConfigPrefix(server *remote.Server) string {
	if server.User == "root" {
		return ""
	}
	return `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
}

// reader reads the serialized arrays of strings that PHP put in the cache.
type reader struct{ rest string }

func (r *reader) header(kind string) (int, error) {
	size, rest, found := strings.Cut(strings.TrimPrefix(r.rest, kind+":"), ":")
	n, err := strconv.Atoi(size)
	if !strings.HasPrefix(r.rest, kind+":") || !found || err != nil || n < 0 {
		return 0, errPins
	}
	r.rest = rest
	return n, nil
}

func (r *reader) text() (string, error) {
	n, err := r.header("s")
	if err != nil || len(r.rest) < n+3 || r.rest[0] != '"' || r.rest[n+1:n+3] != `";` {
		return "", errPins
	}
	value := r.rest[1 : n+1]
	r.rest = r.rest[n+3:]
	return value, nil
}

func (r *reader) array(entry func(key string) error) error {
	n, err := r.header("a")
	if err != nil || !strings.HasPrefix(r.rest, "{") {
		return errPins
	}
	r.rest = r.rest[1:]
	for range n {
		key, err := r.text()
		if err != nil {
			return err
		}
		if err := entry(key); err != nil {
			return err
		}
	}
	if !strings.HasPrefix(r.rest, "}") {
		return errPins
	}
	r.rest = r.rest[1:]
	return nil
}
