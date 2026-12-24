package backupstorage

import (
	"context"
	"strconv"
	"strings"
	"time"

	"app/internal/remote"
)

// Files in the helper container of a stream.
const (
	streamFIFO = "/tmp/stream.fifo"
	streamSize = "/tmp/stream.size"
	streamDone = "/tmp/archive.done"
	pipeLog    = "/tmp/mc-pipe.log"

	// completionInProgress is in the error of a repeated CompleteMultipartUpload.
	completionInProgress = "multipart completion is already in progress"
)

// StreamCommand is streamToS3Command(): it writes the output of a script to the object and prints its size.
func (t *Transfer) StreamCommand(script, object string) string {
	destination := remote.Quote("temporary/" + t.Storage.Bucket + object)
	// `mc pipe --quiet` panics in recent mc releases, so its progress goes to a log. Each progress frame starts with "\r", and awk
	// keeps the last frame and the errors.
	// `mc pipe` sends Content-MD5, which a bucket with Object Lock needs, only with a checksum option. A key that cannot read the
	// lock hides it, so the upload runs again when the bucket asks for the checksum.
	stream := `set -o pipefail; lock=$(mc retention info --default --json` + t.Resolve + " " + remote.Quote("temporary/"+t.Storage.Bucket) + ` 2>/dev/null || true)` +
		` && case "$lock" in *'"enabled":"Enabled"'*) checksum=` + strings.TrimLeft(ChecksumOption, " ") + ` ;; *) checksum= ;; esac` +
		// StreamedSize needs the number of bytes and the marker of a complete archive.
		` && upload() { rm -f ` + streamDone + " " + streamSize + " " + streamFIFO + ` && mkfifo ` + streamFIFO +
		` && { wc -c <` + streamFIFO + ` >` + streamSize + ` & } && { { ` + script + `; } && touch ` + streamDone + `; }` +
		` | tee ` + streamFIFO + ` | mc pipe` + t.Resolve + ` "$@" ` + destination + ` >/dev/null 2>` + pipeLog + `; rc=$?; wait; return $rc; }` +
		` && (upload $checksum || { status=$?;` +
		` if [ -z "$checksum" ] && grep -qi ` + remote.Quote(ChecksumRequired) + " " + pipeLog + `; then upload` + ChecksumOption + `; status=$?; fi;` +
		` [ $status -eq 0 ] || { awk -F ` + remote.Quote(`\r`) + " " + remote.Quote(`{ print $NF }`) + " " + pipeLog + ` >&2; exit $status; }; })` +
		` && mc stat --json` + t.Resolve + " " + destination +
		` | sed -n ` + remote.Quote(`s/.*"size":\([0-9][0-9]*\).*/\1/p`)
	return "docker exec " + remote.Quote(t.Container) + " sh -c " + remote.Quote(stream)
}

var (
	streamDelays = []int{10, 30}
	// A provider that still completes the upload can need many minutes.
	completionDelays = []int{10, 20, 30, 60, 60, 60, 120, 120, 120, 300, 300, 300, 300}
)

// StreamedSize is completedStreamSize(): `mc pipe` can fail after the object is complete. When the complete archive went into
// the stream, it waits for an object of that size. It returns 0 when there is none.
func (t *Transfer) StreamedSize(ctx context.Context, failure error, object string) int64 {
	out, err := t.run(ctx, remote.Opts{IgnoreErrors: true}, "docker exec "+remote.Quote(t.Container)+" sh -c "+remote.Quote("test -f "+streamDone+" && cat "+streamSize))
	if err != nil {
		return 0
	}
	size, err := strconv.ParseInt(strings.TrimSpace(out.Text), 10, 64)
	if err != nil || size <= 0 {
		return 0
	}
	if t.HasObject(ctx, object, size) {
		return size
	}
	delays := streamDelays
	if strings.Contains(strings.ToLower(failure.Error()), completionInProgress) {
		delays = completionDelays
	}
	for _, delay := range delays {
		if t.HTTP.Sleep(ctx, time.Duration(delay)*time.Second) != nil {
			return 0
		}
		if t.HasObject(ctx, object, size) {
			return size
		}
	}
	return 0
}
