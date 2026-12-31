package workload

import (
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/models"
)

const (
	maxFiles      = 64
	maxFileBytes  = 1024 * 1024
	maxTotalBytes = 4 * 1024 * 1024
)

var fileModePattern = regexp.MustCompile(`^0?[0-7]{3}$`)

var forbiddenFilePrefixes = []string{"/proc", "/sys", "/dev", "/run/secrets"}

// ValidFilePath is the path rule of Sentinel for a file (UpdateNodeWorkloadFiles::validPath).
func ValidFilePath(path string) bool {
	if len(path) > 4096 || !strings.HasPrefix(path, "/") || path == "/" || strings.HasSuffix(path, "/") || !utf8.ValidString(path) {
		return false
	}
	for _, r := range path {
		if r == ',' || unicode.IsControl(r) {
			return false
		}
	}
	for _, component := range strings.Split(path[1:], "/") {
		if component == "" || component == "." || component == ".." {
			return false
		}
	}
	for _, prefix := range forbiddenFilePrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return false
		}
	}
	return true
}

// filesProblem is UpdateNodeWorkloadFiles::problem() for an application.
func filesProblem(u *apiwrite.Unit, workload *models.NodeWorkload) (string, error) {
	files, err := workloadFiles(u, workload)
	if err != nil || len(files) == 0 {
		return "", err
	}
	var composeFiles []any
	if latest, err := latestRevision(u.Ctx, workload.ID); err != nil {
		return "", err
	} else if latest != nil {
		configuration, err := openMap(u.Crypt, &latest.Configuration)
		if err != nil {
			return "", err
		}
		composeFiles, _ = configuration.Get("files").([]any)
	}
	reserved := 0
	if text(workload.DatabaseType) == "" {
		ca, err := clusterCA(u, workload)
		if err != nil {
			return "", err
		}
		if ca != "" {
			reserved = 1
		}
	}
	if len(files)+len(composeFiles)+reserved > maxFiles {
		message := "A container can have at most " + itoa(maxFiles) + " files"
		if len(composeFiles) > 0 {
			message += ", with the " + itoa(len(composeFiles)) + " files of the Compose file"
		}
		if reserved > 0 {
			message += " and the CA certificate of the cluster"
		}
		return message + ".", nil
	}
	total := 0
	decode := func(item any) string {
		m, _ := item.(*apiwrite.Map)
		if m == nil {
			return ""
		}
		raw, _ := base64.StdEncoding.DecodeString(apiwrite.String(m.Get("content_base64")))
		return string(raw)
	}
	for _, item := range composeFiles {
		total += len(decode(item))
	}
	for _, file := range files {
		total += len(decode(file))
	}
	if total > maxTotalBytes {
		return "The files of a container can have at most 4 MiB together.", nil
	}
	volumes, err := volumeMounts(u, workload)
	if err != nil {
		return "", err
	}
	var volumePaths []string
	for _, volume := range volumes {
		volumePaths = append(volumePaths, apiwrite.String(volume.Get("container_path")))
	}
	taken := []string{}
	for _, item := range composeFiles {
		if m, ok := item.(*apiwrite.Map); ok && m != nil {
			taken = append(taken, apiwrite.String(m.Get("path")))
		}
	}
	for _, file := range files {
		path := apiwrite.String(file.Get("path"))
		content := decode(file)
		if len(content) > maxFileBytes {
			return "The file " + path + " is larger than 1 MiB.", nil
		}
		if strings.Contains(content, "\x00") {
			return "The file " + path + " contains a null byte.", nil
		}
		if !ValidFilePath(path) {
			return "The path " + path + " is invalid. Use an absolute path to a file without .., //, a comma, or a trailing /, and not below /proc, /sys, /dev, or /run/secrets.", nil
		}
		for _, volume := range volumePaths {
			if path == volume || strings.HasPrefix(path, strings.TrimSuffix(volume, "/")+"/") || strings.HasPrefix(volume, path+"/") {
				return "The file " + path + " conflicts with the volume at " + volume + ".", nil
			}
		}
		for _, other := range taken {
			if path == other || strings.HasPrefix(path, other+"/") || strings.HasPrefix(other, path+"/") {
				if path == other {
					return "The path " + path + " is used twice.", nil
				}
				return "The file " + path + " conflicts with the file " + other + ".", nil
			}
		}
		taken = append(taken, path)
	}
	return "", nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// SaveFileMounts validates and saves the file mounts of a workload. The next deploy applies them.
func SaveFileMounts(u *apiwrite.Unit, workloadID int64, mounts []*apiwrite.Map) error {
	normalized := make([]any, 0, len(mounts))
	for _, mount := range mounts {
		path := strings.TrimSpace(apiwrite.String(mount.Get("path")))
		content := apiwrite.String(mount.Get("content"))
		mode := strings.TrimSpace(apiwrite.String(mount.Get("mode")))
		if len(path) == 0 || len(path) > 4096 {
			return invalid("path", "The path field is required.")
		}
		if len(content) > maxFileBytes {
			return invalid("content", "The content field must not be greater than "+itoa(maxFileBytes)+" characters.")
		}
		if mode != "" {
			if !fileModePattern.MatchString(mode) {
				return invalid("mode", "The mode is 3 or 4 octal digits, like 0644.")
			}
			for len(mode) < 4 {
				mode = "0" + mode
			}
		}
		normalized = append(normalized, apiwrite.M("path", path, "content", content, "mode", mode))
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return err
	}
	var values any
	if len(normalized) > 0 {
		values = normalized
	}
	if err := models.Update(u.Ctx, workload, apiwrite.M("file_mounts", values)); err != nil {
		return err
	}
	if problem, err := filesProblem(u, workload); err != nil {
		return err
	} else if problem != "" {
		return invalid("path", problem)
	}
	return nil
}

// FileMountRows is the rows for the Files state of the page and API.
type FileMountRow struct {
	Key, Path, Content, Mode string
	Compose                  bool
}

// FileMountList reads the stored mounts. Content is empty when the caller may not view it.
func FileMountList(u *apiwrite.Unit, workload *models.NodeWorkload, canView bool) ([]FileMountRow, error) {
	mounts, err := fileMounts(u, workload)
	if err != nil {
		return nil, err
	}
	rows := make([]FileMountRow, 0, len(mounts))
	for _, mount := range mounts {
		content := ""
		if canView {
			content = mount.Content
		}
		rows = append(rows, FileMountRow{Key: fmt.Sprintf("%x", md5.Sum([]byte(mount.Path))), Path: mount.Path, Content: content, Mode: mount.Mode})
	}
	return rows, nil
}
