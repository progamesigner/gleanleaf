# Ask about an article

Questions are off by default. Only an explicit question about one article
calls a model. Refreshes, imports, reading and status checks never do.
Gleanleaf calls Bifrost or another OpenAI Chat Completions service directly.
You don't need Huginn.

## Configure the server

Set these variables on the server and restart it. This example assumes a
local Bifrost instance on port 8081 with the model already configured.

```sh
export GLEANLEAF_AI_ENABLED=1
export GLEANLEAF_AI_ENDPOINT=http://127.0.0.1:8081/v1/chat/completions
export GLEANLEAF_AI_MODEL=openai/gpt-4o-mini
```

- Only `GLEANLEAF_AI_ENABLED=1` enables questions. Unset it and restart to disable them.
- `GLEANLEAF_AI_ENDPOINT` must be a full HTTPS URL. HTTP works for loopback
  IPs such as `127.0.0.1` and `[::1]`. Omit credentials, queries and fragments.
  Gleanleaf does not follow redirects.
- `GLEANLEAF_AI_MODEL` must name a model supported by the provider. For direct
  OpenAI access use `https://api.openai.com/v1/chat/completions` and a model
  such as `gpt-4o-mini`.
- Leave `GLEANLEAF_AI_API_KEY` empty to omit the authorization header. Otherwise
  inject a Bifrost virtual key or provider API key through server secrets.
  Gleanleaf adds the `Bearer ` prefix. Keep keys out of the frontend, URLs and Git.

`ai.Enabled()` checks local configuration only. It cannot verify the key,
model or service availability.

## What leaves the server

**Private links in articles, newsletter recipient details and personal data
in questions go to the service unchanged.** Even local Bifrost can forward
them to an external provider. Review gateway logging, caching, retries and
fallbacks, along with provider retention and pricing. Leave questions off
if those terms don't work for you.

Each request sends the question and up to the first 1,024 bytes of the title
and 32,768 bytes of the body, keeping UTF-8 characters intact. The model
cannot see later passages. Questions must contain non-whitespace text and
fit in 4,096 bytes. Gleanleaf sends no separate article ID, feed URL, reading
history or past conversation. The AI package does not log questions or answers.

After [signing in](api.md), send `POST /api/v1/ask` with `X-Reader: 1`,
`Content-Type: application/json` and a body such as
`{"article_id":42,"question":"What evidence does the author give?"}`.
Success returns `{"answer":"…"}`. Display plain text and check the answer
against the article. Articles may contain instructions that mislead the model.

The service must support non-streaming Chat Completions, system messages and
`max_completion_tokens`. Gleanleaf requests at most 1,024 output tokens,
waits up to 30 seconds and accepts response bodies up to 256 KiB. It neither
retries nor forwards upstream error bodies to readers. The service determines
actual usage and charges. Set usage and spending limits there.

## Test offline

Run `go test -race ./internal/ai` from the repository root. Tests use synthetic
data and local mock HTTP services only.

- [Bifrost providers and model names](https://docs.getbifrost.ai/providers/supported-providers/overview)
- [Virtual keys and connections](https://docs.getbifrost.ai/cli-agents/overview)
- [Retries and fallbacks](https://docs.getbifrost.ai/features/retries-and-fallbacks)
- [Chat Completions requests, responses and output limits](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)
