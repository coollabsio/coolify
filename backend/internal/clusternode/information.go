package clusternode

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/nodelink"
	"app/internal/phptime"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const informationTime = 12 * time.Second

// RefreshInformation reads the hardware, the usage and the versions of the Node, and stores them in its metadata.
func RefreshInformation(ctx context.Context, s *apiwrite.Service, link nodelink.Link, node *models.Node) error {
	ctx, cancel := context.WithTimeout(ctx, informationTime)
	defer cancel()
	result, err := nodelink.Send(ctx, link, node.UUID, &controlv1.Command{
		CommandType: protocol.CapabilitySystemInfo, Payload: &controlv1.Command_SystemInfo{SystemInfo: &controlv1.SystemInfoRequest{}},
	})
	if err != nil {
		return err
	}
	info := result.GetSystemInfo()
	if info == nil || info.GetSentinelVersion() == "" {
		return errors.New("Sentinel returned no information about the server")
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := MergeMetadata(u.Ctx, node.ID, information(info, time.UnixMilli(result.GetObservedAtUnixMs()), u.Now()),
			apiwrite.M("sentinel_version", Limit(info.GetSentinelVersion(), 100)))
		return err
	})
}

func information(info *controlv1.SystemInfoResult, observed, now time.Time) *apiwrite.Map {
	system := strings.TrimSpace(info.GetOperatingSystem() + " " + info.GetOperatingSystemVersion())
	values := apiwrite.M(
		"hostname", optional(info.Hostname), "os", orUnknown(&system), "arch", orUnknown(info.Architecture), "kernel", orUnknown(info.KernelVersion),
		"cpus", int64(info.GetCpuCount()), "memory_bytes", int64(info.GetMemoryBytes()),
		"disk_total_bytes", bytes(info.DiskTotalBytes), "disk_available_bytes", bytes(info.DiskAvailableBytes), "uptime_since", nil,
		"sentinel_version", info.GetSentinelVersion(), "boot_id", optional(info.BootId),
		"container_runtime", optional(info.ContainerRuntime), "container_runtime_version", optional(info.ContainerRuntimeVersion),
		"cpu_usage_percent", optional(info.CpuUsagePercent), "memory_used_bytes", bytes(info.MemoryUsedBytes),
		"memory_available_bytes", bytes(info.MemoryAvailableBytes),
		"load_average", apiwrite.M("one", optional(info.LoadAverageOne), "five", optional(info.LoadAverageFive), "fifteen", optional(info.LoadAverageFifteen)),
	)
	if info.UptimeSeconds != nil {
		values.Set("uptime_since", phptime.ISO(observed.Add(-time.Duration(info.GetUptimeSeconds())*time.Second)))
	}
	if check := info.GetGpuCdiCheck(); check != "" {
		devices := []any{}
		for _, name := range info.GetGpuCdiDevices() {
			if strings.HasPrefix(name, "nvidia.com/gpu=") {
				devices = append(devices, Limit(name, 200))
			}
		}
		values.Set("gpu_cdi_devices", devices)
		values.Set("gpu_cdi_check", Limit(check, 500))
	}
	switch info.GetRuntimeEvents() {
	case "":
	case "unavailable":
		values.Set("runtime_events", "unavailable")
	default:
		values.Set("runtime_events", "watching")
	}
	// Only the server that orders the certificates of the cluster reports them. An empty list keeps the last report.
	if reports := info.GetIngressCertificates(); len(reports) > 0 {
		certificates := []any{}
		for _, report := range reports[:min(len(reports), 10_000)] {
			certificates = append(certificates, apiwrite.M("host", Limit(report.GetHost(), 253), "status", Limit(report.GetStatus(), 32), "not_after", report.GetNotAfter(),
				"error", Limit(report.GetError(), 500), "next_attempt_at", report.GetNextAttemptAt()))
		}
		values.Set("ingress_certificates", certificates)
		values.Set("ingress_certificates_at", observed.Unix())
	}
	values.Set("ingress_tls_key_id", Limit(info.GetIngressTlsKeyId(), 64))
	values.Set("collected_at", phptime.ISO(observed))
	// The clock of Coolify. Checks for old data compare with it, because the clock of the Node can be wrong.
	values.Set("received_at", phptime.ISO(now))
	values.Set("source", "sentinel")
	return values
}

func optional[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func bytes(value *uint64) any {
	if value == nil {
		return nil
	}
	return int64(*value)
}

func orUnknown(value *string) string {
	if value == nil || *value == "" {
		return "Unknown"
	}
	return *value
}

// Limit is mb_substr($text, 0, $length), for text that comes from a Node.
func Limit(text string, length int) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	if utf8.RuneCountInString(text) <= length {
		return text
	}
	return string([]rune(text)[:length])
}
