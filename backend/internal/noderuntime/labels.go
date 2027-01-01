package noderuntime

import (
	"errors"
	"fmt"
	"strings"

	"app/internal/apiwrite"
)

// ParseLabels is NodeRuntimeOptions::parseLabels(). proxyLabels tells whether a Traefik or Caddy label is in the text.
func ParseLabels(text string) (labels []Label, proxyLabels bool, err error) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	labels = []Label{}
	for number, line := range strings.Split(text, "\n") {
		line = phpTrim(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "=") {
			return nil, false, fmt.Errorf("Line %d of the labels has no =. Write each label as key=value.", number+1)
		}
		key, value, _ := strings.Cut(line, "=")
		key = phpTrim(key)
		lower := strings.ToLower(key)
		if len(key) > 255 || !labelKey.MatchString(key) {
			return nil, false, fmt.Errorf("The label key %s is not valid. Use 1 to 255 letters, digits, ., _, /, or -, starting with a letter or a digit.", key)
		}
		for _, prefix := range reservedLabelPrefixes {
			if strings.HasPrefix(lower, prefix) {
				return nil, false, fmt.Errorf("The label %s cannot be set. Labels that start with %s belong to Coolify or Podman.", key, prefix)
			}
		}
		if lower == "podman_systemd_unit" {
			return nil, false, fmt.Errorf("The label %s cannot be set. It belongs to Podman.", key)
		}
		if len(value) > 4096 || strings.ContainsRune(value, 0) {
			return nil, false, fmt.Errorf("The value of the label %s can have at most 4096 characters.", key)
		}
		for _, other := range labels {
			if other.Key == key {
				return nil, false, fmt.Errorf("The label %s is set more than once.", key)
			}
		}
		proxyLabels = proxyLabels || strings.HasPrefix(lower, "traefik.") || strings.HasPrefix(lower, "caddy")
		labels = append(labels, Label{Key: key, Value: value})
	}
	if len(labels) > MaxLabels {
		return nil, false, errors.New("Use at most 64 labels.")
	}
	return labels, proxyLabels, nil
}

// ReservedLabel tells whether a label belongs to Coolify or Podman.
func ReservedLabel(key string) bool {
	key = strings.ToLower(phpTrim(key))
	return key == "podman_systemd_unit" || slicesContainsFunc(reservedLabelPrefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

// LabelsMap returns the user_labels list of a revision configuration.
func LabelsMap(labels []Label) []any {
	list := make([]any, len(labels))
	for i, label := range labels {
		list[i] = mapLabel(label)
	}
	return list
}

func mapLabel(label Label) any { return apiwrite.M("key", label.Key, "value", label.Value) }
