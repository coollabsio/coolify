package main

// Each import registers its jobs with live.Register. Add one line per package.
import (
	_ "app/internal/jobs/basic"
	_ "app/internal/jobs/cloud"
	_ "app/internal/jobs/conf"
	_ "app/internal/jobs/messages"
	_ "app/internal/jobs/team"
)
