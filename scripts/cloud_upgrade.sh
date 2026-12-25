set -e
export IMAGE=$1
docker system prune -af
docker compose pull
read -p "Press Enter to update Coolify to $IMAGE..." </dev/tty
while ! (docker exec coolify sh -c "if command -v coolify > /dev/null; then coolify deployments:running; else php artisan tinker --execute='isAnyDeploymentInprogress()'; fi" && docker compose up --remove-orphans --force-recreate -d --wait && echo $IMAGE > last_version); do sleep 1; done