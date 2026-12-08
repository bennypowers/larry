![Larry the Cow](https://wiki.gentoo.org/images/thumb/b/b8/Larry-nefarius-v2.svg/600px-Larry-nefarius-v2.svg.png)

> [!important]
> Install Gentoo. Do a Linux

# larry

CLI tool for managing a Gentoo overlay repository.

## Commands

| Command          | Description                                                  |
| ---------------- | ------------------------------------------------------------ |
| `larry manage`   | Interactive session: check, bump, prepare, test              |
| `larry upstream` | Check packages for upstream version updates                  |
| `larry bump`     | Create a new versioned ebuild from the latest                |
| `larry prepare`  | Download distfiles, generate deps tarballs, upload, manifest |
| `larry import`   | Import an ebuild from another overlay                        |
| `larry test`     | Test-build an ebuild locally or in a podman container        |
| `larry test sync` | Update the test container image (rebuild if older than 24 h) |

## Installation

```bash
make install    # installs to $GOPATH/bin or /usr/local/bin
```

## Quick Start

### Manage packages interactively

`larry manage` starts a TUI to interactively manage your packages. `b` to bump, `?` for more keys.

## More Documentation

- [Commands Reference](docs/commands.md)
- [Architecture](docs/architecture.md)
- [Contributing](docs/contributing.md)
- [Man Pages](docs/man/)
