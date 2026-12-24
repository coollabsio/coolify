# Settings of the Go services. Everything is off by default, and then PHP does all the work.
#   COOLIFY_GO_ROUTES     requests that Go serves: api,web,webhooks,mcp or all
#   COOLIFY_GO_JOBS       jobs of Go requests and the Go scheduler that Go runs: class names or all
#   COOLIFY_GO_SCHEDULER  true starts the schedule in Go

go_routes() {
    routes=",$(printf %s "${COOLIFY_GO_ROUTES:-}" | tr -d ' '),"
    for group in "$@"; do
        case "$routes" in
            *",$group,"* | *,all,*) return 0 ;;
        esac
    done
    return 1
}

go_jobs() { [ -n "${COOLIFY_GO_JOBS:-}" ] || [ "${COOLIFY_GO_SCHEDULER:-}" = true ]; }

idle() {
    echo "   INFO  $1 is disabled, sleeping."
    exec sleep infinity
}

# run <memory limit> <program> [argument...]: the limit is the soft limit of the Go runtime.
run() {
    export GOMEMLIMIT="${COOLIFY_GO_MEMORY_LIMIT:-$1}"
    shift
    echo "   INFO  Starting ${1##*/} ..."
    exec php /usr/local/lib/coolify-go/run.php "$@"
}
