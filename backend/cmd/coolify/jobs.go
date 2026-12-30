package main

// Each import registers its jobs with live.Register. Add one line per package.
import (
	_ "app/internal/broadcast"
	_ "app/internal/jobs/backups"
	_ "app/internal/jobs/basic"
	_ "app/internal/jobs/cloud"
	_ "app/internal/jobs/conf"
	_ "app/internal/jobs/creds"
	_ "app/internal/jobs/deploy"
	_ "app/internal/jobs/deploydb"
	_ "app/internal/jobs/deploysvc"
	_ "app/internal/jobs/hooks"
	_ "app/internal/jobs/messages"
	_ "app/internal/jobs/misc"
	_ "app/internal/jobs/nodes"
	_ "app/internal/jobs/ops"
	_ "app/internal/jobs/servers"
	_ "app/internal/jobs/team"
)
