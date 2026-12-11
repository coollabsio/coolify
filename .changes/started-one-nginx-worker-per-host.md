---
type: fixed
---
One nginx worker per host CPU in each database proxy and static site, which used up the Linux AIO limit `fs.aio-max-nr` on large servers ([#12824](https://github.com/coollabsio/coolify/issues/12824))

- Database proxies run 2 nginx workers and are recreated automatically
- Static sites run one nginx worker per CPU of the CPU limit in `Resource Limits` (rounded up), or 2 without a limit, from the next deployment
