---
type: fixed
prerelease: true
---
Server error of `POST /config/links/{uuid}/resume` without `confirm=1` when the stored `coolify.json` is not valid

- The answer is a 422 with the errors of the file, and the link stays suspended
- With `confirm=1`, the link resumes, and the answer is a 200 with a failed revision
