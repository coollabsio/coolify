/**
 * Call a Livewire method and reject when its request fails.
 *
 * The promise of a Livewire 3 `$wire.method()` call never settles after a failed
 * request (HTTP error or no connection), so code after `await` never runs.
 *
 * @param {object} wire The `$wire` object of the component
 * @param {string} method
 * @param {...unknown} params
 * @returns {Promise<unknown>}
 */
export function callLivewire(wire, method, ...params) {
    let unhook;

    return new Promise((resolve, reject) => {
        unhook = wire.$hook('commit', ({ commit, fail }) => {
            if (commit.calls.some((call) => call.method === method)) {
                fail(() => reject(new Error(`Livewire request failed: ${method}`)));
            }
        });

        wire.$call(method, ...params).then(resolve, reject);
    }).finally(() => unhook());
}
