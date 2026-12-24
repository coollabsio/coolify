#!/bin/sh
# Routes the groups of COOLIFY_GO_ROUTES to Go. Without a group, Nginx keeps the configuration of the PHP image.
. /usr/local/lib/coolify-go/groups.sh
source=/usr/local/share/coolify-go/nginx
rm -f /etc/nginx/conf.d/coolify-go.conf /etc/nginx/server-opts.d/zz-coolify-go.conf
go_routes api web webhooks mcp || exit 0

for group in $(printf %s "$COOLIFY_GO_ROUTES" | tr ',' ' '); do
    case "$group" in
        api | web | webhooks | mcp | all) ;;
        *) echo "   WARN  COOLIFY_GO_ROUTES has the unknown group \"$group\"." ;;
    esac
done

webhook_post=coolify_php webhook_get=coolify_php
go_routes webhooks && webhook_post=coolify_go_api
go_routes web && webhook_get=coolify_go_web
sed "s/WEBHOOK_POST/$webhook_post/; s/WEBHOOK_GET/$webhook_get/" "$source/http.conf" > /etc/nginx/conf.d/coolify-go.conf

# "zz-" puts the locations behind those of security.conf, because the first regular expression wins.
{
    cat "$source/fallback.conf"
    go_routes api && cat "$source/api.conf"
    go_routes mcp && cat "$source/mcp.conf"
    go_routes webhooks web && cat "$source/webhooks.conf"
    go_routes web && cat "$source/web.conf"
    [ "${COOLIFY_GO_ROUTE_LOG:-}" = true ] && echo 'access_log /dev/stdout coolify_go;'
    :
} > /etc/nginx/server-opts.d/zz-coolify-go.conf
echo "   INFO  Go serves the routes: $COOLIFY_GO_ROUTES"
