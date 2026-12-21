# Private service sockets

On Linux, `Listen(runtimePath, GatewaySocket)` and `Listen(runtimePath, CasaOSSocket)` serve `<runtimePath>/private/gateway.sock` and `casaos.sock`. Mount only the intended private API routes on these listeners. `NewClient` connects to those sockets without a TCP fallback; HTTP URLs supply only the request path and host, not the network destination.

The runtime directory must already exist. Every traversed directory, including symlink targets and their ancestors, must be owned by root or the effective user and not group/world writable. Runtime path symlinks are supported (including Debian's `/var/run`); the symlinks themselves must also be owned by root or the effective user. The `private` directory cannot be a symlink, is created if absent, and must be owned by the effective user with mode `0700`. Socket files are `0600`; persistent per-name `.lock` files coordinate listeners and must not be removed while a listener is running. Linux peer credentials must identify root or the effective user. The implementation uses `/proc/self/fd`, which must be available. Other platforms fail closed.

On Linux, socket tests create temporary runtime directories under `HOME`, not the default `/tmp`: all ancestors must satisfy the same ownership and write-permission checks. Setting `TMPDIR` alone does not make an unsafe `/tmp` ancestor trusted. Run the tests with a writable `HOME` under trusted ancestors (for example `/root` in a root-run container).

The external gateway, notify and share clients use these sockets exclusively, so their respective private listeners must be deployed before migrating callers. The gateway constructor retries socket connections and `/ping` readiness for up to 10 seconds; it does not read `management.url` or fall back to TCP.

## Public CasaOS socket

`CasaOSPublicSocket` (`casaos-public.sock`) serves CasaOS's public, JWT-authenticated router and is separate from the privileged `casaos.sock`. `NewPublicTransport(runtimePath)` is an `http.Transport` hard-wired to it, using the same hardened dialer as `NewClient` (no TCP fallback, no proxy environment, no overall timeout, so WebSocket/upgrade traffic works). `NewTransport(runtimePath, socketName)` is the generic form. `CasaOSPublicTarget` (`casaos-unix://public`) is a sentinel gateway route target: match it only as an exact string, never parse it. `CasaOSPublicPrefixes()` lists the route prefixes the public socket serves; add any new CasaOS prefix there before deployment.

## Public upstream registry

`PublicUpstreams()` (deep copies), `PublicUpstreamByTarget` and `PublicUpstreamBySocket` describe every service Gateway may reach over a public socket: five services:

| Name | Socket | Target | Prefixes |
| --- | --- | --- | --- |
| `casaos` | `casaos-public.sock` | `casaos-unix://public` | see `CasaOSPublicPrefixes()` |
| `user-service` | `user-service-public.sock` | `casaos-unix://user-service` | `/v1/users`, `/v2/users`, `/doc/v2/users`, `/.well-known/jwks.json` |
| `app-management` | `app-management-public.sock` | `casaos-unix://app-management` | `/v1/apps`, `/v1/container`, `/v1/app-categories`, `/v1doc/v1/app_management`, `/v2/app_management`, `/doc/v2/app_management` |
| `message-bus` | `message-bus-public.sock` | `casaos-unix://message-bus` | `/v2/message_bus`, `/doc/v2/message_bus` |
| `local-storage` | `local-storage-public.sock` | `casaos-unix://local-storage` | `/v1/usb`, `/v1/disks`, `/v1/storage`, `/v2/local_storage`, `/doc/v2/local_storage` |
 `NewPublicTransportFor(runtimePath, upstream)` is hard-wired to `upstream.Socket`. A registry test forbids duplicate names/sockets/targets and overlapping prefixes.

## UserService private socket

`UserServiceSocket` (`user-service.sock`) is private and never a public upstream. `external.GetPublicKey` fetches `GET /.well-known/jwks.json` and `external.ParseToken` posts `/v1/users/parse-token` over it, with no TCP fallback; `user-service.url` is no longer read. UserService must serve both routes on this listener.

## MessageBus private socket

`MessageBusSocket` (`message-bus.sock`) is private and never a public upstream; the public router is `MessageBusPublicSocket`. Local services register event/action types, publish and subscribe over it. `external.NewMessageBusHTTPClient(runtimePath)` is an HTTP client for it (10s timeout, no redirects) and `external.MessageBusServer` (`http://unix/v2/message_bus`) is the base URL for generated clients; the URL supplies only host and path. `external.DialMessageBus(ctx, runtimePath)` returns a raw hardened connection for WebSocket subscribers; the caller owns and must close it. There is no TCP or `/tmp/message-bus.sock` fallback: `message-bus.url` is no longer read, and `GetMessageBusAddress` and `PublishEventInSocket` were removed.
