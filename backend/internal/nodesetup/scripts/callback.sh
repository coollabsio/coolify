set -eu
url=@@url@@
if command -v curl >/dev/null; then
    curl --fail --silent --show-error --connect-timeout 5 --max-time 10 --output /dev/null "$url"
elif command -v wget >/dev/null; then
    wget --quiet --timeout=10 --tries=1 --output-document=/dev/null "$url"
else
    echo 'The server requires curl or wget to validate the Coolify callback URL.' >&2
    exit 1
fi