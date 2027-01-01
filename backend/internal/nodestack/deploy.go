package nodestack

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/nodelink"
	"app/internal/nodescale"
	"app/internal/notify"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// The states of a stack deployment. The column deploy_status of the stack also has "queued".
const (
	Queued    = "queued"
	Deploying = "deploying"
	Deployed  = "deployed"
	Failed    = "failed"
)

const (
	// maxAge ends a deployment that cannot go on, for example because of an error in Coolify. A service has its own shorter limit.
	maxAge   = 6 * time.Hour
	stepTime = 10 * time.Minute
	maxError = 2000
)

var errActive = &workload.Refusal{Message: "A deployment of this stack is already queued or running."}

func active(stack *models.NodeStack) bool {
	return text(stack.DeployStatus) == Queued || text(stack.DeployStatus) == Deploying
}

// Deploy starts a deployment of each service, in the order of depends_on.
//
// The caller loads the stack with the team of the user and checks clusternode.AllowsStack with the level Deploy. Errors for the user are
// a *workload.Refusal.
func Deploy(u *apiwrite.Unit, id int64, requester *int64) (*models.NodeStackDeployment, error) {
	stack, err := models.Lock[models.NodeStack](u.Ctx, id)
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return nil, errGone
	}
	if active(stack) {
		return nil, errActive
	}
	file, err := Parse(stack.ComposeRaw)
	if err != nil {
		return nil, err
	}
	if err := file.mayUse(u, requester, stack.TeamID); err != nil {
		return nil, err
	}
	return start(u, stack, requester, false)
}

// start stores the deployment. Advance does its work. The caller holds the lock of the stack.
func start(u *apiwrite.Unit, stack *models.NodeStack, requester *int64, push bool) (*models.NodeStackDeployment, error) {
	deployment, err := models.Create[models.NodeStackDeployment](u.Ctx, apiwrite.M("node_stack_id", stack.ID, "requested_by_id", requester, "status", Deploying, "is_push", push))
	if err != nil {
		return nil, err
	}
	u.Dispatch(workload.StackJob(stack.ID))
	return deployment, models.Update(u.Ctx, stack, apiwrite.M("deploy_status", Queued, "deploy_error", nil, "deploy_notified_at", nil, "pending_commit_sha", nil))
}

// ContinueAll starts the next step of each stack deployment, each minute. The end of a service starts it too, but that job can get lost.
func ContinueAll(ctx context.Context, s *apiwrite.Service) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		stacks, err := models.Pluck[models.NodeStackDeployment, int64](u.Ctx, "node_stack_id", "id", "status='deploying'")
		for _, stack := range stacks {
			u.Dispatch(workload.StackJob(stack))
		}
		return err
	})
}

// Advance is DeployNodeStackJob. It does the next step of the deployment and returns without waiting for a service. The rows of the
// operations are the state, so a second run at any time does no harm.
func Advance(ctx context.Context, s *apiwrite.Service, link nodelink.Link, id int64) error {
	return clusternode.WithLock(ctx, s, fmt.Sprintf("node-stack-deploy:%d", id), stepTime, 5*time.Second, func(ctx context.Context) error {
		r := &rollout{s: s, link: link}
		if err := r.load(ctx, id); err != nil || r.deployment == nil {
			return err
		}
		err := r.step(ctx)
		if refusal, ok := refused(err); ok {
			return r.end(ctx, refusal.Message)
		}
		if err != nil && r.deployment.CreatedAt != nil && time.Since(*r.deployment.CreatedAt) > maxAge {
			log.Printf("nodestack: cannot deploy stack %s: %v", r.stack.UUID, err)
			return r.end(ctx, "The deployment did not end. Deploy the stack again.")
		}
		return err
	})
}

// rollout is one step of a deployment.
type rollout struct {
	s          *apiwrite.Service
	link       nodelink.Link
	stack      *models.NodeStack
	deployment *models.NodeStackDeployment
}

func (r *rollout) load(ctx context.Context, id int64) error {
	return r.s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if r.stack, err = models.Lock[models.NodeStack](u.Ctx, id); err != nil || r.stack == nil {
			return err
		}
		if r.deployment, err = models.First[models.NodeStackDeployment](u.Ctx, "id", "node_stack_id=$1 AND status='deploying'", id); err != nil || r.deployment == nil {
			return err
		}
		if text(r.stack.DeployStatus) != Deploying {
			return models.Update(u.Ctx, r.stack, apiwrite.M("deploy_status", Deploying))
		}
		return nil
	})
}

func (r *rollout) group() string { return workload.StackGroup + r.deployment.UUID }

// progress is where the deployment of a service is.
type progress struct {
	*models.NodeWorkload
	done, active, updated bool
	failure               string
}

func (r *rollout) step(ctx context.Context) error {
	if gitOf(r.stack) != nil {
		if err := r.checkout(ctx); err != nil {
			return err
		}
		if done, err := r.build(ctx); err != nil || !done {
			return err
		}
	}
	file, err := Parse(r.stack.ComposeRaw)
	if err != nil {
		return err
	}
	waits := file.dependencies()
	var list []*progress
	if err := r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := file.mayUse(u, r.deployment.RequestedByID, r.stack.TeamID); err != nil {
			return err
		}
		list, err = r.read(u, file)
		return err
	}); err != nil {
		return err
	}
	if len(list) == 0 {
		return refuse("The stack has no services.")
	}
	stopped := func() bool {
		return text(r.deployment.Error) != "" || slices.ContainsFunc(list, func(p *progress) bool { return p.failure != "" })
	}
	find := func(name string) *progress {
		if at := slices.IndexFunc(list, func(p *progress) bool { return *p.StackService == name }); at >= 0 {
			return list[at]
		}
		return nil
	}
	for _, p := range list {
		if stopped() {
			break
		}
		ready := !slices.ContainsFunc(waits[*p.StackService], func(d Dependency) bool { other := find(d.Service); return other != nil && !other.done })
		if p.done || p.active || !ready {
			continue
		}
		err := r.scale(ctx, p.NodeWorkload)
		if err == nil {
			_, err = workload.DeployIn(ctx, r.s, r.link, p.ID, r.deployment.RequestedByID, r.group())
		}
		if refusal, ok := refused(err); ok {
			p.failure = refusal.Message
		} else if err != nil {
			return err
		}
		p.active = err == nil
	}
	running := slices.ContainsFunc(list, func(p *progress) bool { return p.active })
	at := slices.IndexFunc(list, func(p *progress) bool { return p.failure != "" })
	switch {
	case at < 0 && text(r.deployment.Error) == "":
		if running {
			return nil
		}
		if slices.ContainsFunc(list, func(p *progress) bool { return !p.done }) {
			return errors.New("no service can start") // The check for a cycle makes this impossible.
		}
		return r.end(ctx, "")
	case at >= 0 && text(r.deployment.Error) == "":
		// A refusal leaves no operation, so the row keeps the reason while the other services end.
		failed := list[at]
		reason := fmt.Sprintf("The service %s did not %s: %s", *failed.StackService, condition(*failed.StackService, waits), clusternode.Limit(strings.TrimRight(failed.failure, "."), 1200)+".")
		if err := r.s.InTx(ctx, func(u *apiwrite.Unit) error {
			return models.Update(u.Ctx, r.deployment, apiwrite.M("error", reason))
		}); err != nil {
			return err
		}
	}
	if running {
		return nil
	}
	var updated, not []string
	for _, p := range list {
		if p.updated {
			updated = append(updated, *p.StackService)
		} else if !p.done {
			not = append(not, *p.StackService)
		}
	}
	if len(updated) == 0 {
		return r.end(ctx, *r.deployment.Error+" No service was updated.")
	}
	return r.end(ctx, *r.deployment.Error+" Updated: "+strings.Join(updated, ", ")+". Not updated: "+strings.Join(not, ", ")+". Deploy again or fix the service that failed.")
}

// scale places the replicas that the service misses, or removes the extra ones. With too few servers the service runs with fewer.
func (r *rollout) scale(ctx context.Context, service *models.NodeWorkload) error {
	placed, err := workload.Replicas(r.s.Context(ctx), service.ID)
	if err != nil || int64(placed) == service.Replicas {
		return err
	}
	var actor clusternode.Actor // A push has no user, and the file of the repository is trusted.
	if user := r.deployment.RequestedByID; user != nil {
		if actor, err = webauth.StoredAccess(ctx, r.s.DB, *user, r.stack.TeamID); err != nil {
			return err
		}
	}
	_, err = nodescale.Scale(ctx, r.s, service.ID, service.Replicas, r.deployment.RequestedByID, actor, nil, false, true)
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return refuse("%s", invalid.Errors.First())
	}
	return err
}

// condition is what the other services wait for.
func condition(service string, waits map[string][]Dependency) string {
	found := map[string]bool{}
	for _, list := range waits {
		for _, dependency := range list {
			found[dependency.Condition] = found[dependency.Condition] || dependency.Service == service
		}
	}
	switch {
	case found[afterSuccess]:
		return "complete successfully"
	case found[afterHealthy]:
		return "become healthy"
	}
	return "start"
}

func (r *rollout) read(u *apiwrite.Unit, file *File) ([]*progress, error) {
	services, err := Services(u.Ctx, r.stack.ID)
	if err != nil {
		return nil, err
	}
	operations, err := models.List[models.NodeOperation](u.Ctx, "id", "notification_group=$1", r.group())
	if err != nil {
		return nil, err
	}
	running := file.running()
	var list []*progress
	for _, service := range services {
		if !slices.ContainsFunc(running, func(d definition) bool { return d.name == *service.StackService }) {
			u.Dispatch(deleteService(service.ID, r.deployment.RequestedByID)) // An earlier deletion failed.
			continue
		}
		p := &progress{NodeWorkload: service}
		for _, operation := range operations {
			if operation.NodeWorkloadID == nil || *operation.NodeWorkloadID != service.ID {
				continue
			}
			p.done, p.active, p.failure = operation.Status == clusternode.Succeeded, !clusternode.Final(operation.Status), ""
			switch {
			case p.done:
				p.updated = true
			case operation.Status == clusternode.Cancelled && text(operation.Error) == "":
				p.failure = "the deployment was cancelled"
			case !p.active:
				if p.failure = text(operation.Error); p.failure == "" {
					p.failure = "the deployment did not finish in time"
				}
			}
		}
		if r.deployment.IsPush && !p.done && !p.active && p.failure == "" && service.SourceType == "image" {
			// A push changes only what builds from the repository, so a database does not restart for each push.
			changed, hash, err := workload.Pending(u, service)
			if err != nil {
				return nil, err
			}
			p.done = !changed && hash != ""
		}
		list = append(list, p)
	}
	return list, nil
}

// end stores the result, tells the team, and starts the deployment of a commit that was pushed in the meantime.
func (r *rollout) end(ctx context.Context, failure string) error {
	return r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		stack, err := models.Lock[models.NodeStack](u.Ctx, r.stack.ID)
		if err != nil || stack == nil {
			return err
		}
		deployment, err := models.Lock[models.NodeStackDeployment](u.Ctx, r.deployment.ID)
		if err != nil || deployment == nil || deployment.Status != Deploying {
			return err
		}
		status, class := Deployed, "ClusterDeploymentSuccess"
		if failure != "" {
			status, class = Failed, "ClusterDeploymentFailed"
		}
		reason := optional(clusternode.Limit(failure, maxError))
		if err := models.Update(u.Ctx, deployment, apiwrite.M("status", status, "error", reason, "finished_at", u.Now())); err != nil {
			return err
		}
		if err := models.Update(u.Ctx, stack, apiwrite.M("deploy_status", status, "deploy_error", reason, "deploy_notified_at", u.Now())); err != nil {
			return err
		}
		if err := u.Savepoint(func() error { return tell(u, stack, class, deployment.CommitSha) }); err != nil {
			log.Printf("nodestack: cannot notify the team about a deployment: %v", err)
		}
		if stack.PendingCommitSha != nil {
			_, err = start(u, stack, nil, true)
		}
		return err
	})
}

func tell(u *apiwrite.Unit, stack *models.NodeStack, class string, commit *string) error {
	type place struct {
		Project     string `db:"project"`
		Environment string `db:"environment"`
	}
	places, err := models.Select[place](u.Ctx, "SELECT p.uuid AS project, e.uuid AS environment FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", stack.EnvironmentID)
	if err != nil || len(places) == 0 {
		return err
	}
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil || settings == nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Notifications\Node\` + class, Args: handoff.Args{
		"notifiable": handoff.Model("Team", stack.TeamID), "resource": handoff.Model("NodeStack", stack.ID), "deployment_uuid": stack.UUID,
		"deployment_url": notify.BaseURL(settings) + "/project/" + places[0].Project + "/environment/" + places[0].Environment + "/cluster-stack/" + stack.UUID,
		"commitSha":      optional(text(commit)),
	}})
	return nil
}
