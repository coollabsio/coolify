package dockerconf

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"time"

	"app/internal/apivulnerabilities"
	"app/internal/phpserialize"
	"app/internal/remote"
)

// Pin is a scanned build of an image that waits for the next start of a resource. See App\Services\ImageScan\ImageStartPin.
type Pin struct{ image, ref, pull string }

// pinTime is how long a pin waits. After it, the start pulls the tag.
const pinTime = 6 * time.Hour

func pinKey(class string, id int64) string {
	return "image-scan:start-pin:" + class + ":" + strconv.FormatInt(id, 10)
}

// TakePins is ImageStartPin::take() without a server: it reads the pins of a resource and removes them.
func TakePins(ctx context.Context, cache remote.RedisCache, class string, id int64) ([]Pin, error) {
	stored, err := cache.PullValue(ctx, pinKey(class, id))
	return readPins(stored), err
}

// TakePinsOn gives the pins of an application to each of its servers once, because each server runs its own deployment.
func TakePinsOn(ctx context.Context, cache remote.RedisCache, class string, id, server int64) ([]Pin, error) {
	stored, err := cache.GetValue(ctx, pinKey(class, id))
	pins := readPins(stored)
	if err != nil || len(pins) == 0 {
		return nil, err
	}
	// A new pin changes the set, so that every server takes it again.
	sum := md5.Sum([]byte(stored.Encode()))
	first, err := cache.AddValue(ctx, pinKey(class, id)+":taken:"+strconv.FormatInt(server, 10)+":"+hex.EncodeToString(sum[:]), true, pinTime)
	if err != nil || !first {
		return nil, err
	}
	return pins, nil
}

func readPins(stored *phpserialize.Value) (pins []Pin) {
	for _, item := range stored.Items() {
		ref, _ := item.Value.Get("ref").Str()
		pull, _ := item.Value.Get("pull").Str()
		pins = append(pins, Pin{image: item.Key.String(), ref: ref, pull: pull})
	}
	return pins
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
