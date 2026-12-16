---
icon: material/database-clock
---

Under the `cache` config option Lighthouse can be configured to use an external cache system.
Currently, only Redis is supported (in additional to in-memory caching).

## `redis_addr`
<span class="badge badge-purple" title="Value Type">string</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_REDIS_ADDR`</span>

The `redis_addr` option sets the address of a Redis server to be used as a cache backend.
If set, Lighthouse initializes Redis caching at startup. If not set or empty, no external cache is used and in-memory defaults apply.

Typical formats:

- `hostname:port` (e.g. `localhost:6379`)
- `ip:port` (e.g. `10.0.0.5:6379`)

??? file "config.yaml"

    ```yaml
    cache:
      redis_addr: "localhost:6379"
    ```

## `username`
<span class="badge badge-purple" title="Value Type">string</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_USERNAME`</span>

Sets the Redis ACL username used to authenticate to the server.
Leave empty when Redis is configured without ACL users.

??? file "config.yaml"

    ```yaml
    cache:
      redis_addr: "localhost:6379"
      username: "app-user"
    ```

## `password`
<span class="badge badge-purple" title="Value Type">string</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_PASSWORD`</span>

Sets the password for Redis authentication. Used with or without `username`
depending on your Redis setup.

??? file "config.yaml"

    ```yaml
    cache:
      redis_addr: "localhost:6379"
      password: "s3cr3t-pass"
    ```

## `redis_db`
<span class="badge badge-purple" title="Value Type">integer</span>
<span class="badge badge-blue" title="Default Value">0</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_REDIS_DB`</span>

Selects the Redis logical database index to use. Defaults to `0` if not
set. Common deployments use `0`; choose another index when sharing a
Redis instance with other applications.

??? file "config.yaml"

    ```yaml
    cache:
      redis_addr: "localhost:6379"
      redis_db: 1
    ```

## `disabled`
<span class="badge badge-purple" title="Value Type">boolean</span>
<span class="badge badge-blue" title="Default Value">`false`</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_DISABLED`</span>

Disables caching entirely when set to `true`. Lighthouse uses a no-op cache and does not persist or reuse responses.

!!! warning

    This has serious performance implications. Only disable caching for testing / debuging!

    When the cache JTI backend is used (`storage.endpoint_auth.jti_backend: cache`), JTI replay prevention
    switches to a dedicated in-memory cache so client assertions remain replay-safe.

??? file "config.yaml"

    ```yaml
    cache:
      disabled: true
    ```

## `max_lifetime`
<span class="badge badge-purple" title="Value Type">[duration](../index.md#time-duration-configuration-options)</span>
<span class="badge badge-green" title="If this option is required or optional">optional</span>
<span class="badge badge-cyan" title="Environment Variable">`LH_CACHE_MAX_LIFETIME`</span>

Sets the maximum lifetime for cached entries. When configured, this upper bound controls how long items may remain 
in the cache before they are considered expired and refreshed. If unset or `0`, no upper limit is used.

If the cache JTI backend is used (`storage.endpoint_auth.jti_backend: cache`) and this value is shorter than
the JTI retention period (6 minutes: the 5-minute assertion lifetime plus 1 minute of clock-skew buffer),
LightHouse logs a warning at startup and uses a dedicated in-memory JTI cache with that retention period
instead of the shared cache.

??? file "config.yaml"

    ```yaml
    cache:
      max_lifetime: "6h"
    ```
