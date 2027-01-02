package cloneresource

import (
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/internal/storages"
	"app/models"
)

// Service is clone_service(). The parser makes the applications, databases and volumes of the clone, so their names are
// the names of its Compose file.
func Service(u *apiwrite.Unit, r Request) (*apiwrite.Record, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	if r.Name == "" {
		r.Name = CloneName(r.Source.Text("name"), uuid)
	}
	c := &copier{Unit: u, Request: r, clone: u.Replicate(r.Source, "config_key", "config_meta")}
	if err := c.save(c.clone, c.place(apiwrite.M("name", r.Name, "uuid", uuid, "destination_id", r.Destination.ID(),
		"destination_type", r.Destination.Model.Class, "server_id", r.Destination.Server.ID))); err != nil {
		return nil, err
	}
	if err := c.tags(); err != nil {
		return c.clone, err
	}
	if err := c.tasks("service_id"); err != nil {
		return c.clone, err
	}
	if err := c.variables(r.Source, c.clone, "config_meta"); err != nil {
		return c.clone, err
	}
	if err := c.secretLinks(); err != nil {
		return c.clone, err
	}
	if _, err := composestore.ParseService(u, c.clone); err != nil {
		return c.clone, err
	}
	var databases [][2]*apiwrite.Record
	for _, kind := range []string{"service_application", "service_database"} {
		pairs, err := c.parts(kind)
		if err != nil {
			return c.clone, err
		}
		if kind == "service_database" {
			databases = pairs
		}
	}
	for _, pair := range databases {
		if err := c.backups(pair[0], pair[1]); err != nil {
			return c.clone, err
		}
	}
	if r.From != nil {
		Transfer(u, r.Source, r.From, r.Destination.Server, c.copies, nil, nil)
	}
	return c.clone, c.dnsRecords()
}

// parts fills the parts of the clone from the parts of the source with the same name, and gives these pairs.
func (c *copier) parts(kind string) (pairs [][2]*apiwrite.Record, err error) {
	sources, err := c.List(kind, "id", "service_id=$1", c.Source.ID())
	if err != nil {
		return nil, err
	}
	byName := map[string]*apiwrite.Record{}
	for _, source := range sources {
		byName[source.Text("name")] = source
	}
	clones, err := c.List(kind, "id", "service_id=$1", c.clone.ID())
	if err != nil {
		return nil, err
	}
	for _, clone := range clones {
		if err := c.save(clone, apiwrite.M("status", "exited")); err != nil {
			return nil, err
		}
		source := byName[clone.Text("name")]
		if source == nil {
			continue
		}
		pairs = append(pairs, [2]*apiwrite.Record{source, clone})
		if err := c.partFiles(source, clone); err != nil {
			return nil, err
		}
		if err := c.partVolumes(source, clone); err != nil {
			return nil, err
		}
	}
	return pairs, nil
}

// partFiles copies the content. The saved Compose file has no "content:" anymore, so the parser made each bind a
// directory.
func (c *copier) partFiles(source, clone *apiwrite.Record) error {
	sources, err := filesOf(c.Unit, source)
	if err != nil {
		return err
	}
	byMount := map[string]*models.LocalFileVolume{}
	for _, from := range sources {
		byMount[phpvalue.OrEmpty(from.MountPath)] = from
	}
	files, err := filesOf(c.Unit, clone)
	if err != nil {
		return err
	}
	for _, file := range files {
		from := byMount[phpvalue.OrEmpty(file.MountPath)]
		if from == nil {
			continue
		}
		if !from.IsDirectory && from.ContentText(c.Crypt) == nil {
			if err := c.readContent(storages.New(c.Unit, from, source, c.Source)); err != nil {
				return err
			}
		}
		if err := models.Update(c.Ctx, file, apiwrite.M("content", from.ContentText(c.Crypt), "is_directory", from.IsDirectory, "chown", from.Chown, "chmod", from.Chmod)); err != nil {
			return err
		}
	}
	return nil
}

// readContent stores the content that the file has on the server of the source. PHP ignores a server that does not
// answer: the clone then gets an empty file.
func (c *copier) readContent(file *storages.File) error {
	if file.IsOutside() {
		return nil
	}
	server, err := file.Server()
	if err != nil {
		return nil
	}
	// No row stays locked during the SSH commands.
	if err := c.Commit(); err != nil {
		return err
	}
	content, err := file.On(server).Load(c.Ctx, file.LocalFileVolume)
	if err != nil || content == nil {
		return nil
	}
	return models.Update(c.Ctx, file.LocalFileVolume, apiwrite.M("content", *content, "is_directory", false))
}

func (c *copier) partVolumes(source, clone *apiwrite.Record) error {
	if !c.CopyData {
		return nil
	}
	targets, err := volumesOf(c.Unit, clone)
	if err != nil {
		return err
	}
	byMount := map[string]*models.LocalPersistentVolume{}
	for _, target := range targets {
		byMount[target.MountPath] = target
	}
	volumes, err := volumesOf(c.Unit, source)
	if err != nil {
		return err
	}
	for _, volume := range volumes {
		if target := byMount[volume.MountPath]; target != nil {
			c.copies = append(c.copies, Copy{volume.Name, target.Name, &target.ID})
		}
	}
	return nil
}
