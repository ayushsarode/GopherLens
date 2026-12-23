# GopherLens

Go code review in your terminal, with AI fixes powered by
[GMI Cloud](https://www.gmicloud.ai/en).

It finds problems that compile and pass `go vet` but still bite in production,
such as a `defer` inside a loop or an HTTP call with no timeout.

## Quick start

Needs Go 1.26 or newer.

```sh
git clone https://github.com/ayushsarode/GoSentry.git
cd GoSentry
go install ./cmd/gopherlens
```

Then, in your Go project:

```sh
gopherlens scan ./...
```

## AI fixes with GMI Cloud

Create a key in the GMI Cloud console (Settings → API Keys), then:

```sh
export GMICLOUD_API_KEY=your-key
export GMICLOUD_MODEL=deepseek-ai/DeepSeek-V4-Pro   # optional
gopherlens scan ./...
```

Select a finding and press `a` to get a fix, review the diff, then press `a`
again to apply it.

Pressing `a` on a finding with no built-in fix sends that file to GMI Cloud, and
normal inference billing applies. Without a key, nothing is sent.

## How it works

![GopherLens architecture: the CLI runs the engine and rules over your Go files, shows findings as a report or an interactive review, and gets AI fixes from GMI Cloud](docs/architecture.png)

[Edit the diagram](docs/architecture.excalidraw) on [excalidraw.com](https://excalidraw.com).

## Keys

| Key | Action |
| --- | --- |
| `j` / `k` | next / previous finding |
| `a` | fix the selected finding |
| `/` | search |
| `?` | all keys |
| `q` | quit |

## More

Flags, rules, config, CI use and architecture are in the
[reference](docs/REFERENCE.md).
