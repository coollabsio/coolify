package migrations

import "context"

func revertSomeLocalVolumeEncryption(ctx context.Context) error {
	return decryptVolumePaths(newRun(ctx))
}

// decryptVolumePaths also deletes the volumes that have the resource and the mount path of an older one.
func decryptVolumePaths(r *run) error {
	seen := map[[3]string]bool{}
	var kept []row
	err := r.each("local_file_volumes", "fs_path mount_path resource_id resource_type", "", func(list []row) error {
		for _, volume := range list {
			for _, column := range []string{"fs_path", "mount_path"} {
				if plain, ok := r.decrypt(volume.text(column)); ok && volume.truthy(column) {
					value := volume[column]
					value.String = plain
					volume[column] = value
				}
			}
			key := [3]string{volume.text("mount_path"), volume.text("resource_id"), volume.text("resource_type")}
			if !seen[key] {
				seen[key] = true
				kept = append(kept, volume)
			} else if err := r.exec("DELETE FROM local_file_volumes WHERE id = $1::bigint", volume.text("id")); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, volume := range kept {
		if err := r.save("local_file_volumes", volume.text("id"), changes{"fs_path": volume["fs_path"], "mount_path": volume["mount_path"]}); err != nil {
			return err
		}
	}
	return nil
}
