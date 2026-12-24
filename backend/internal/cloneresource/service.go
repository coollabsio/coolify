package cloneresource

import (
	"app/internal/apiwrite"
	"app/internal/composestore"
	"app/internal/storages"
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
		"destination_type", r.Destination.Model.Class, "server_id", r.Destination.Server.ID()))); err != nil {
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
		Transfer(u, r.Source, r.From, r.Destination.Server, c.copies, nil)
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

func (c *copier) byMount(kind string, part *apiwrite.Record) (map[string]*apiwrite.Record, error) {
	list, err := c.children(kind, "resource", part, "id")
	byMount := map[string]*apiwrite.Record{}
	for _, storage := range list {
		byMount[storage.Text("mount_path")] = storage
	}
	return byMount, err
}

// partFiles copies the content. The saved Compose file has no "content:" anymore, so the parser made each bind a
// directory.
func (c *copier) partFiles(source, clone *apiwrite.Record) error {
	sources, err := c.byMount("local_file_volume", source)
	if err != nil {
		return err
	}
	files, err := c.children("local_file_volume", "resource", clone, "id")
	if err != nil {
		return err
	}
	for _, file := range files {
		from := sources[file.Text("mount_path")]
		if from == nil {
			continue
		}
		if !apiwrite.Bool(from.Raw("is_directory")) && from.Get("content") == nil {
			if err := c.readContent(storages.New(c.Unit, from, source, c.Source)); err != nil {
				return err
			}
		}
		if err := c.save(file, apiwrite.M("content", from.Get("content"), "is_directory", from.Get("is_directory"), "chown", from.Get("chown"), "chmod", from.Get("chmod"))); err != nil {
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
	content, err := file.On(server).Load(c.Ctx, file.Record)
	if err != nil || content == nil {
		return nil
	}
	return c.save(file.Record, apiwrite.M("content", *content, "is_directory", false))
}

func (c *copier) partVolumes(source, clone *apiwrite.Record) error {
	if !c.CopyData {
		return nil
	}
	targets, err := c.byMount("local_persistent_volume", clone)
	if err != nil {
		return err
	}
	volumes, err := c.children("local_persistent_volume", "resource", source, "id")
	if err != nil {
		return err
	}
	for _, volume := range volumes {
		if target := targets[volume.Text("mount_path")]; target != nil {
			c.copies = append(c.copies, Copy{volume.Text("name"), target.Text("name"), target})
		}
	}
	return nil
}
