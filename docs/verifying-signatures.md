# Verifying webhook signatures

Every delivery this service sends is signed so your receiver can prove it came
from us and hasn't been tampered with or replayed. This guide shows how to
verify a delivery. Verification is a few lines of code and you should always do
it before trusting a webhook.

## What we send

Each delivery is an HTTP `POST` with a JSON body and these headers:

| Header                  | Meaning                                                       |
| ----------------------- | ------------------------------------------------------------- |
| `Webhook-Id`            | The event id. Stable across retries — use it to **dedupe**.   |
| `Webhook-Timestamp`     | Unix time (seconds) when the delivery was signed.             |
| `Webhook-Signature`     | Space-separated list of `v1,<base64>` signatures (see below). |
| `X-Webhook-Delivery-Id` | This delivery attempt's id (changes on replay).               |
| `X-Webhook-Event-Type`  | The event `type`, e.g. `order.paid`.                          |
| `Content-Type`          | Always `application/json`.                                    |

The scheme follows [Standard Webhooks](https://www.standardwebhooks.com).

## The signature

The signed content is the exact string

```
{Webhook-Id}.{Webhook-Timestamp}.{raw request body}
```

signed with **HMAC-SHA256** and **base64 (standard)** encoded. The
`Webhook-Signature` header is a space-separated list so we can rotate secrets
without breaking you; a request verifies if **any** entry matches.

```
Webhook-Signature: v1,g0G8l... [v1,<older-secret-signature>]
```

> **The secret.** When you create an endpoint, the response's `signing_secret`
> is **base64url-encoded** (raw, no padding). You must **decode it to raw bytes**
> and use those bytes as the HMAC key. Signing with the base64 string itself is
> the single most common mistake and will never match.

## Steps

1. Read the three `Webhook-*` headers. Reject if any is missing.
2. Reject if `Webhook-Timestamp` is too far from now (e.g. more than 5 minutes,
   in either direction). This is your **replay protection** — do it *before*
   comparing signatures.
3. Decode your endpoint's `signing_secret` from base64url to raw bytes.
4. Compute `HMAC-SHA256(secret_bytes, "{id}.{timestamp}.{body}")` and base64
   (standard) encode it.
5. Compare it, in **constant time**, against each `v1,...` entry in
   `Webhook-Signature`. Accept on the first match.
6. Dedupe on `Webhook-Id`: delivery is at-least-once, so the same event id can
   legitimately arrive more than once.

Verify against the **raw bytes** you received, before any JSON parsing or
re-serialization — re-encoding changes bytes and breaks the signature.

## Examples

### Go

```go
package receiver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Verify reports whether r's signature is valid for the given raw body. secret
// is the base64url signing_secret string from the endpoint-creation response.
func Verify(r *http.Request, body []byte, secret string, tolerance time.Duration) error {
	id := r.Header.Get("Webhook-Id")
	tsRaw := r.Header.Get("Webhook-Timestamp")
	sigHeader := r.Header.Get("Webhook-Signature")
	if id == "" || tsRaw == "" || sigHeader == "" {
		return errors.New("missing signature headers")
	}

	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return errors.New("bad timestamp")
	}
	if d := time.Since(time.Unix(ts, 0)); d < -tolerance || d > tolerance {
		return errors.New("timestamp outside tolerance")
	}

	key, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil {
		return errors.New("bad secret encoding")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + tsRaw + "."))
	mac.Write(body)
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	for _, part := range strings.Split(sigHeader, " ") {
		if _, sig, ok := strings.Cut(part, ","); ok &&
			hmac.Equal([]byte(sig), []byte(expected)) {
			return nil
		}
	}
	return errors.New("no matching signature")
}
```

### Node.js

```js
const crypto = require("crypto");

// rawBody must be the exact bytes received (e.g. express.raw()), not a
// re-serialized object. secret is the base64url signing_secret.
function verify(headers, rawBody, secret, toleranceSec = 300) {
  const id = headers["webhook-id"];
  const ts = headers["webhook-timestamp"];
  const sigHeader = headers["webhook-signature"];
  if (!id || !ts || !sigHeader) throw new Error("missing signature headers");

  const skew = Math.abs(Math.floor(Date.now() / 1000) - Number(ts));
  if (!Number.isFinite(skew) || skew > toleranceSec) {
    throw new Error("timestamp outside tolerance");
  }

  const key = Buffer.from(secret, "base64url");
  const expected = crypto
    .createHmac("sha256", key)
    .update(`${id}.${ts}.`)
    .update(rawBody)
    .digest("base64");

  const ok = sigHeader.split(" ").some((part) => {
    const sig = part.split(",")[1];
    if (!sig || sig.length !== expected.length) return false;
    return crypto.timingSafeEqual(Buffer.from(sig), Buffer.from(expected));
  });
  if (!ok) throw new Error("no matching signature");
}
```

### Python

```python
import base64
import hashlib
import hmac
import time


def verify(headers, raw_body: bytes, secret: str, tolerance_sec: int = 300) -> None:
    """headers: case-insensitive mapping; secret: base64url signing_secret."""
    wid = headers.get("Webhook-Id")
    ts = headers.get("Webhook-Timestamp")
    sig_header = headers.get("Webhook-Signature")
    if not (wid and ts and sig_header):
        raise ValueError("missing signature headers")

    if abs(int(time.time()) - int(ts)) > tolerance_sec:
        raise ValueError("timestamp outside tolerance")

    # base64url decode, restoring padding the service strips.
    key = base64.urlsafe_b64decode(secret + "=" * (-len(secret) % 4))
    signed = f"{wid}.{ts}.".encode() + raw_body
    expected = base64.b64encode(hmac.new(key, signed, hashlib.sha256).digest()).decode()

    for part in sig_header.split(" "):
        _, _, sig = part.partition(",")
        if sig and hmac.compare_digest(sig, expected):
            return
    raise ValueError("no matching signature")
```

## Testing your integration

The Go reference verifier lives in the service itself
(`internal/delivery.Verify`) and is what the service's own tests use. If you
want a known-good vector to test against, sign a message with the documented
scheme and confirm your receiver accepts it:

```
id        = "evt_123"
timestamp = "1700000000"
body      = {"hello":"world"}
secret    = (base64url) the signing_secret from endpoint creation
```
