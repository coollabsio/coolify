package noderuntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodeexec"
	"app/internal/nodelink"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

func commandTimeout(workload *models.NodeWorkload) int64 {
	timeout := workload.DeploymentCommandTimeout
	if timeout == 0 {
		timeout = 300
	}
	if timeout < 1 {
		timeout = 1
	}
	if timeout > MaxCommandTimeout {
		timeout = MaxCommandTimeout
	}
	return timeout
}

func objectMap(value *models.JSON) *apiwrite.Map {
	if value != nil {
		if decoded, ok := value.Decode().(*apiwrite.Map); ok && decoded != nil {
			return decoded
		}
	}
	return apiwrite.M()
}

func copyMap(source *apiwrite.Map, skip ...string) *apiwrite.Map {
	out := apiwrite.M()
	if source == nil {
		return out
	}
	for _, key := range source.Keys() {
		if containsString(skip, key) {
			continue
		}
		out.Set(key, source.Get(key))
	}
	return out
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func appendMap(target, source *apiwrite.Map) *apiwrite.Map {
	if source == nil {
		return target
	}
	for _, key := range source.Keys() {
		target.Set(key, source.Get(key))
	}
	return target
}

// runCommand runs `sh -c command` in the container with workload.exec.v1, as RunNodeWorkloadCommand does.
func runCommand(ctx context.Context, link nodelink.Link, node *models.Node, container, command string, timeout int64, redact func(string) string) *apiwrite.Map {
	result, err := nodeexec.Run(ctx, nil, node, container, []string{"sh", "-c", command}, time.Duration(timeout)*time.Second)
	if err != nil {
		return apiwrite.M("status", "failed", "error", redact(truncateRunes(err.Error(), 2000)))
	}
	succeeded := result.ExitCode != nil && *result.ExitCode == 0 && !result.TimedOut && result.Error == ""
	status := "failed"
	if succeeded {
		status = "succeeded"
	}
	var exitCode any
	if result.ExitCode != nil {
		exitCode = int64(*result.ExitCode)
	}
	return apiwrite.M("status", status, "exit_code", exitCode, "output", redact(string(result.Output)),
		"truncated", result.Truncated, "timed_out", result.TimedOut, "error", redact(result.Error))
}

// runningContainer is RunNodeWorkloadCommand::runningContainers()->first(): the running container of the workload on the
// first Node by ID, with the newest runtime creation first.
func runningContainer(u *apiwrite.Unit, workload *models.NodeWorkload) (*models.Node, string, error) {
	containers, err := models.List[models.NodeContainer](u.Ctx, "node_id, runtime_created_at DESC NULLS LAST, id DESC",
		"node_workload_id=$1 AND state='running' AND name LIKE $2", workload.ID, "coolify-"+workload.UUID+"-%")
	if err != nil {
		return nil, "", err
	}
	for _, container := range containers {
		node, err := models.FirstOwned[models.Node](u.Ctx, workload.TeamID, "", "id=$2", container.NodeID)
		if err != nil {
			return nil, "", err
		}
		if node == nil {
			continue
		}
		return node, container.Name, nil
	}
	return nil, "", nil
}

func containerInstance(operation *models.NodeOperation) int64 {
	request := objectMap(&operation.Request)
	instance := apiwrite.Int(request.Get("instance"))
	if instance < 1 {
		instance = 1
	}
	return instance
}

func slotContainerName(workload *models.NodeWorkload, instance int64, slot string) string {
	if slot != "main" && slot != "next" {
		return ""
	}
	name := "coolify-" + workload.UUID
	if instance > 1 {
		name += fmt.Sprintf("-%d", instance)
	}
	return name + "-" + slot
}

func postContainer(workload *models.NodeWorkload, operation *models.NodeOperation) string {
	request := objectMap(&operation.Request)
	container, _ := request.Get("container").(*apiwrite.Map)
	if container == nil {
		return ""
	}
	return slotContainerName(workload, containerInstance(operation), apiwrite.String(container.Get("slot")))
}

// Failure is RunNodeDeploymentCommand::failure(): the text of a failed command.
func Failure(kind string, entry *apiwrite.Map) string {
	if entry == nil {
		return fmt.Sprintf("The %s command failed with exit code unknown.", kind)
	}
	if apiwrite.Bool(entry.Get("timed_out")) {
		return fmt.Sprintf("The %s command timed out.", kind)
	}
	if errorText := apiwrite.String(entry.Get("error")); apiwrite.Filled(errorText) {
		return fmt.Sprintf("The %s command did not run: %s", kind, errorText)
	}
	exit := "unknown"
	if value := entry.Get("exit_code"); value != nil {
		exit = apiwrite.String(value)
	}
	return fmt.Sprintf("The %s command failed with exit code %s.", kind, exit)
}

// CommandLogLines is RunNodeDeploymentCommand::logLines(): the deployment log lines of a pre- or post-deployment command.
func CommandLogLines(result *apiwrite.Map, kind string) []LogLine {
	if result == nil {
		return nil
	}
	entry, _ := result.Get(kind + "_deployment_command").(*apiwrite.Map)
	if entry == nil {
		return nil
	}
	label := "pre-deployment"
	if kind == "post" {
		label = "post-deployment"
	}
	status := "failed"
	if value := entry.Get("status"); value != nil {
		status = apiwrite.String(value)
	}
	if status == "skipped" {
		return []LogLine{{Text: fmt.Sprintf("No container of the old revision runs, so the %s command was skipped.", label)}}
	}
	if value := entry.Get("ran_here"); value != nil && !apiwrite.Bool(value) {
		server := apiwrite.String(entry.Get("server"))
		if server == "" {
			server = "another server"
		}
		return []LogLine{{Text: fmt.Sprintf("The %s command ran with the deploy on server %s: %s.", label, server, status), Error: status == "failed"}}
	}
	container := apiwrite.String(entry.Get("container"))
	if container == "" {
		container = "the container"
	}
	server := apiwrite.String(entry.Get("server"))
	if server == "" {
		server = "unknown"
	}
	lines := []LogLine{{Text: fmt.Sprintf("Running the %s command in %s on server %s.", label, container, server)}}
	output := strings.TrimRight(apiwrite.String(entry.Get("output")), " \t\n\r\x00\x0b")
	for _, line := range lineBreak.Split(output, -1) {
		if line != "" {
			lines = append(lines, LogLine{Text: line, Error: status == "failed"})
		}
	}
	if apiwrite.Bool(entry.Get("truncated")) {
		lines = append(lines, LogLine{Text: "The output was cut at 1 MiB."})
	}
	if status == "succeeded" {
		lines = append(lines, LogLine{Text: fmt.Sprintf("The %s command finished.", label)})
	} else {
		text := Failure(label, entry)
		if kind == "post" {
			text += " Warning: the deploy stays successful."
		}
		lines = append(lines, LogLine{Text: text, Error: true})
	}
	return lines
}

// updateOperationResult locks an operation and sets fields of its result.
func updateOperationResult(ctx context.Context, s *apiwrite.Service, operationID int64, set func(*apiwrite.Map)) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil {
			return err
		}
		result := objectMap(operation.Result)
		set(result)
		return models.Update(u.Ctx, operation, apiwrite.M("result", result))
	})
}

func touchOperation(ctx context.Context, s *apiwrite.Service, operationID int64, busy *time.Duration, cache remote.Cache) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := u.Tx.ExecContext(u.Ctx, `UPDATE node_operations SET updated_at=$1 WHERE id=$2
 AND status IN ('queued','dispatched','running','verifying','uncertain')`, u.Now(), operationID)
		if err != nil {
			return err
		}
		if busy != nil && cache != nil {
			return cache.Put(u.Ctx, fmt.Sprintf("node-operation-busy:%d", operationID), "1", *busy+60*time.Second)
		}
		if cache != nil {
			return cache.Forget(u.Ctx, fmt.Sprintf("node-operation-busy:%d", operationID))
		}
		return nil
	})
}

func waitLock(ctx context.Context, cache remote.Cache, key string, ttl, wait time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	for {
		release, ok, err := cache.Lock(ctx, key, ttl)
		if err != nil {
			return nil, err
		}
		if ok {
			return release, nil
		}
		if !time.Now().Before(deadline) {
			return nil, apiwrite.ErrLockTimeout
		}
		if err := phpvalue.Sleep(ctx, 250*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// CommandFailed is the text for the deployment log when a pre-deployment command did not succeed.
type CommandFailed string

func (e CommandFailed) Error() string { return string(e) }

// PreDeploymentCommand is RunNodeDeploymentCommand::pre(): runs the pre-deployment command in the old container, once for
// the notification group of the operation, and records its result in the operation. A failure is a CommandFailed. It runs under a lock, without an open transaction.
func PreDeploymentCommand(ctx context.Context, s *apiwrite.Service, link nodelink.Link, operationID int64) error {
	var group, command string
	var workload *models.NodeWorkload
	var partOfMove, skip bool
	var recorded *apiwrite.Map
	var timeout int64
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		operation, err := models.Lock[models.NodeOperation](u.Ctx, operationID)
		if err != nil || operation == nil {
			return err
		}
		group = phpvalue.OrEmpty(operation.NotificationGroup)
		partOfMove = apiwrite.Bool(objectMap(&operation.Request).Get("part_of_move"))
		if operation.NodeWorkloadID == nil {
			skip = true
			return nil
		}
		workload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *operation.NodeWorkloadID)
		if err != nil || workload == nil {
			skip = true
			return err
		}
		command = phpTrim(phpvalue.OrEmpty(workload.PreDeploymentCommand))
		if command == "" || group == "" || partOfMove {
			skip = true
			return nil
		}
		timeout = commandTimeout(workload)
		if entry, ok := objectMap(operation.Result).Get("pre_deployment_command").(*apiwrite.Map); ok && entry != nil {
			recorded = entry
		}
		return nil
	})
	if err != nil || skip || workload == nil {
		return err
	}
	if recorded == nil {
		cache, err := s.Cache()
		if err != nil {
			return err
		}
		busy := 2 * time.Duration(timeout+lockMarginSeconds) * time.Second
		if err := touchOperation(ctx, s, operationID, &busy, cache); err != nil {
			return err
		}
		key := "node-pre-deployment:" + group
		ttl := time.Duration(timeout+lockMarginSeconds) * time.Second
		release, err := waitLock(ctx, cache, key+":lock", ttl, ttl)
		if err != nil {
			return err
		}
		stored := apiwrite.M()
		var entry *apiwrite.Map
		if raw, found, err := cache.Get(ctx, key); err == nil && found && raw != "" {
			if decoded, decodeErr := apiwrite.Decode([]byte(raw)); decodeErr == nil {
				if parsed, ok := decoded.(*apiwrite.Map); ok && parsed != nil {
					stored = parsed
				}
			}
		}
		if stored.Len() > 0 {
			entry = copyMap(stored, "output")
			entry.Set("ran_here", false)
		} else {
			var node *models.Node
			var container string
			var secretsErr error
			var redact func(string) string
			err = s.InTx(ctx, func(u *apiwrite.Unit) error {
				current, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workload.ID)
				if err != nil || current == nil {
					return err
				}
				node, container, err = runningContainer(u, current)
				if err != nil || node == nil {
					return err
				}
				redact, secretsErr = workloadRedactor(u, current)
				return nil
			})
			if err != nil {
				release()
				return err
			}
			if node == nil {
				stored = apiwrite.M("status", "skipped")
			} else {
				if secretsErr != nil {
					redact = func(string) string { return remote.Redacted }
				}
				stored = apiwrite.M("server", node.Name, "container", container)
				appendMap(stored, runCommand(ctx, link, node, container, command, timeout, redact))
			}
			if encoded, err := apiwrite.Encode(stored); err == nil {
				if err := cache.Put(ctx, key, string(encoded), 24*time.Hour); err != nil {
					release()
					return err
				}
			}
			entry = copyMap(stored)
			entry.Set("ran_here", true)
		}
		release()
		if err := updateOperationResult(ctx, s, operationID, func(result *apiwrite.Map) {
			result.Set("pre_deployment_command", entry)
		}); err != nil {
			return err
		}
		if err := touchOperation(ctx, s, operationID, nil, cache); err != nil {
			return err
		}
		recorded = entry
	}
	if recorded.Get("status") == "failed" {
		return CommandFailed(Failure("pre-deployment", recorded) + " The deploy stopped, and the old containers keep running.")
	}
	return nil
}

// PostDeploymentCommand is RunNodeDeploymentCommand::post(): runs the post-deployment command in the new container of the
// first server when every operation of the notification group succeeded, and records a warning in its result.
func PostDeploymentCommand(ctx context.Context, s *apiwrite.Service, cache remote.Cache, link nodelink.Link, group string) error {
	var first *models.NodeOperation
	var workload *models.NodeWorkload
	var node *models.Node
	var command, container string
	var timeout int64
	var redact func(string) string
	secretsErr := error(nil)
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		operations, err := models.List[models.NodeOperation](u.Ctx, "id", "notification_group=$1", group)
		if err != nil || len(operations) == 0 {
			return err
		}
		first = operations[0]
		for _, operation := range operations {
			if operation.Status != clusternode.Succeeded {
				first = nil
				return nil
			}
		}
		if first.NodeWorkloadID == nil {
			first = nil
			return nil
		}
		workload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *first.NodeWorkloadID)
		if err != nil || workload == nil {
			first = nil
			return err
		}
		command = phpTrim(phpvalue.OrEmpty(workload.PostDeploymentCommand))
		if command == "" {
			first = nil
			return nil
		}
		timeout = commandTimeout(workload)
		node, err = models.First[models.Node](u.Ctx, "", "id=$1", first.NodeID)
		if err != nil {
			return err
		}
		container = postContainer(workload, first)
		if node != nil && container != "" {
			redact, secretsErr = workloadRedactor(u, workload)
		}
		return nil
	})
	if err != nil || first == nil || workload == nil {
		return err
	}
	if cache == nil {
		return errors.New("no cache for the post-deployment command")
	}
	added, err := cache.Add(ctx, "node-post-deployment:"+group, "1", 24*time.Hour)
	if err != nil || !added {
		return err
	}
	var result *apiwrite.Map
	if node == nil || container == "" {
		result = apiwrite.M("status", "failed", "error", "Coolify did not find the new container.")
	} else {
		if secretsErr != nil {
			redact = func(string) string { return remote.Redacted }
		}
		result = apiwrite.M("server", node.Name, "container", container)
		appendMap(result, runCommand(ctx, link, node, container, command, timeout, redact))
	}
	return updateOperationResult(ctx, s, first.ID, func(operation *apiwrite.Map) {
		operation.Set("post_deployment_command", result)
	})
}
