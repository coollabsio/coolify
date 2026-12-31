package clusterapps

import (
	"context"
	"crypto/md5"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/nodestack"
	"app/internal/workload"
)

// writesCompose tells whether new volumes and files go into the Compose file: the service is of a stack without a repository.
func (p *page) writesCompose() bool { return p.stack != nil && !p.ownStack().hasGit() }

// editCompose changes the Compose file now, and saves it after the transaction, because that asks the registry for the images. then runs
// after the save and gives the text for the user.
func (p *page) editCompose(change func(*nodestack.ComposeFile) error, then func(ctx context.Context, s *apiwrite.Service) (string, error)) error {
	if !p.writesCompose() {
		return &workload.Refusal{Message: "This stack reads its Compose file from Git at each deploy. Change the volumes in the file in the repository."}
	}
	file, err := nodestack.ParseCompose(p.stack.ComposeRaw, *p.workload.StackService)
	if err != nil {
		return err
	}
	if err := change(file); err != nil {
		return err
	}
	acting := p.ownStack().acting()
	p.after = func(ctx context.Context) (string, error) {
		if _, err := nodestack.Edit(ctx, acting.Service, acting.id, file.Dump(), acting.user); err != nil {
			return "", err
		}
		return then(ctx, acting.Service)
	}
	return nil
}

func saying(text string) func(context.Context, *apiwrite.Service) (string, error) {
	return func(context.Context, *apiwrite.Service) (string, error) { return text, nil }
}

// composeFiles are the files of the service in the Compose file, also of a stack with a repository.
func (p *page) composeFiles() []workload.FileMountRow {
	if p.stack == nil || p.workload.StackService == nil {
		return nil
	}
	file, err := nodestack.ParseCompose(p.stack.ComposeRaw, *p.workload.StackService)
	if err != nil {
		return nil // The page still shows the other files.
	}
	rows := []workload.FileMountRow{}
	for _, mounted := range file.Files() {
		rows = append(rows, workload.FileMountRow{Key: fmt.Sprintf("%x", md5.Sum([]byte("compose:"+mounted.Path))), Path: mounted.Path, Content: mounted.Content, Compose: true})
	}
	return rows
}

// composeFilePath is the path of the file of a row, or empty when the file is not in the Compose file.
func (p *page) composeFilePath(key string) string {
	for _, row := range p.composeFiles() {
		if row.Key == key {
			return row.Path
		}
	}
	return ""
}
