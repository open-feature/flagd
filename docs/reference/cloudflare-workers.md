---
description: evaluate flagd flags at the edge with Cloudflare Workers
---

# Cloudflare Workers

![EXPERIMENTAL](https://img.shields.io/badge/status-experimental-red)

[`@openfeature/flagd-ofrep-cf-worker`](https://www.npmjs.com/package/@openfeature/flagd-ofrep-cf-worker) evaluates flagd flag definitions in-process inside a [Cloudflare Worker](https://developers.cloudflare.com/workers/) and serves the results over [OFREP](flagd-ofrep.md).
Evaluation runs at the edge, close to your users, with no flagd process to operate.
Any OFREP provider can consume it.

## Usage

```shell
npm install @openfeature/flagd-ofrep-cf-worker
```

```typescript
import { createOfrepHandler } from '@openfeature/flagd-ofrep-cf-worker';
import flags from './flags.json';

export default {
  fetch: createOfrepHandler({ staticFlags: flags }),
};
```

`flags.json` is a standard [flag definition](flag-definitions.md) file.
The worker serves:

- `POST /ofrep/v1/evaluate/flags/{key}`
- `POST /ofrep/v1/evaluate/flags`

For browser clients, enable CORS with `cors: true` and a specific `corsOrigin`.

## Flag sources and auth

The package evaluates the flags you give it; it doesn't load flags or enforce auth on its own.
The [example worker](https://github.com/open-feature/flagd-ofrep-cf-worker/tree/main/examples/js-worker) shows how to load per-token flag configurations from R2 and check bearer tokens or API keys.

## Compatibility

The worker uses [flagd-core](https://www.npmjs.com/package/@openfeature/flagd-core) with dynamic code generation disabled, as the Workers runtime requires.
It supports the full flag definition: targeting, `fractional`, `sem_ver`, `starts_with`/`ends_with`, metadata, and shared evaluators.

See the [repository](https://github.com/open-feature/flagd-ofrep-cf-worker) for the full API.
