package routes

import (
	"app/handlers/api/tasks"
	"app/internal/api"
)

func taskRoutes(r *api.Router) {
	r.Get("/applications/{uuid}/scheduled-tasks", tasks.ApplicationTasks)
	r.Get("/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", tasks.ApplicationExecutions)
	r.Write("POST /applications/{uuid}/scheduled-tasks", tasks.Create("application"))
	r.Write("PATCH /applications/{uuid}/scheduled-tasks/{task_uuid}", tasks.Update("application"))
	r.Write("DELETE /applications/{uuid}/scheduled-tasks/{task_uuid}", tasks.Delete("application"))
	r.Write("POST /applications/{uuid}/scheduled-tasks/{task_uuid}/execute", tasks.Execute("application"))

	r.Get("/services/{uuid}/scheduled-tasks", tasks.ServiceTasks)
	r.Get("/services/{uuid}/scheduled-tasks/{task_uuid}/executions", tasks.ServiceExecutions)
	r.Write("POST /services/{uuid}/scheduled-tasks", tasks.Create("service"))
	r.Write("PATCH /services/{uuid}/scheduled-tasks/{task_uuid}", tasks.Update("service"))
	r.Write("DELETE /services/{uuid}/scheduled-tasks/{task_uuid}", tasks.Delete("service"))
	r.Write("POST /services/{uuid}/scheduled-tasks/{task_uuid}/execute", tasks.Execute("service"))
}
