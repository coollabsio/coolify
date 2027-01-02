package deploy

import (
	"context"
	"errors"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/remote"
)

// cancelledCode is the code of an exception that must not remove the new containers.
const cancelledCode = 69420

// kind tells the callers that catch an exception what to do with it.
type kind int

const (
	unexpected       kind = iota // Any other error.
	deploymentFailed             // A step of the deployment failed, for example a remote command.
	timedOut                     // The deployment took longer than the timeout of the server.
	approvalRequired             // The commit of a fork pull request waits for an admin.
)

// exception is what a step of the job throws.
type exception struct {
	kind    kind
	message string
	code    int

	logged          bool   // The message is a visible line of the log already.
	summary, detail string // DeploymentException::withSensitiveDetail(). detail is "" without one.
	previous        *exception
	// cause is the Go error behind it, for errors.As.
	cause error
}

func (e *exception) Error() string { return e.message }
func (e *exception) Unwrap() error { return e.cause }

// aborted ends the run without the finally block, as a killed worker does.
type aborted struct{ err error }

// failure is a step of the deployment that failed.
func failure(format string, args ...any) *exception {
	return &exception{kind: deploymentFailed, message: fmt.Sprintf(format, args...)}
}

// loggedFailure is DeploymentException::alreadyLogged().
func loggedFailure(message string) *exception {
	return &exception{kind: deploymentFailed, message: message, logged: true}
}

// runtimeError is an error that is not a failed step.
func runtimeError(format string, args ...any) *exception {
	return &exception{message: fmt.Sprintf(format, args...)}
}

// throw ends the step. Only attempt() and Run() stop the panic.
func throw(err error) {
	var thrown *exception
	if errors.As(err, &thrown) {
		panic(thrown)
	}
	if errors.Is(err, live.ErrMissingModel) {
		panic(aborted{err})
	}
	e := &exception{message: err.Error(), cause: err}
	var command *remote.Error
	if errors.As(err, &command) {
		e.code = command.Code
	}
	panic(e)
}

// throw also ends the run when its context ended.
func (d *deployment) throw(err error) {
	if d.ctx.Err() != nil {
		panic(aborted{context.Cause(d.ctx)})
	}
	throw(err)
}

// check throws a non-nil error.
func (d *deployment) check(err error) {
	if err != nil {
		d.throw(err)
	}
}

// attempt is try { step() } catch (Exception). It returns nil when the step succeeded.
func attempt(step func()) (thrown *exception) {
	defer func() {
		switch p := recover().(type) {
		case nil:
		case *exception:
			thrown = p
		default:
			panic(p)
		}
	}()
	step()
	return nil
}

// tx runs fn in a transaction and throws its error. Run no remote command in it.
func (d *deployment) tx(fn func(u *apiwrite.Unit) error) { d.check(d.Write.InTx(d.ctx, fn)) }

// capture returns what fn panics with.
func capture(fn func()) (panicked any) {
	defer func() { panicked = recover() }()
	fn()
	return nil
}
