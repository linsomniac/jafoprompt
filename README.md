# jafoprompt

`jafoprompt` is a deliberately non-configurable Zsh prompt built to reproduce
Sean's existing oh-my-posh experience without carrying a general theme engine.

It provides:

- a two-line live prompt with a powerlevel-style path shortened to 40 columns;
- a one-line transient prompt in terminal scrollback after a command is accepted;
- cyan input pills for success and red pills for failure or root;
- a native Zsh right prompt containing non-zero status plus `user@host` (and
  therefore disappearing automatically before it would collide with input);
- Git branch, dirty state, and local upstream ahead/behind counts using Nerd
  Font glyphs;
- rounded command duration after five seconds (`6s`, `5m6s`, and so on); and
- OSC 133 marks for WezTerm semantic command selection.

The colors and glyphs intentionally match `/etc/nixos/oh-my-posh.json` as it
existed when this project was created.

## Git latency and process model

There is no daemon, socket, systemd service, or disk cache. Each Zsh stores its
last Git result as an opaque shell variable and starts a lazy renderer when it
needs a prompt.

For each prompt, the renderer first requests current Git state:

1. If Git returns within 250 ms, the initial prompt contains the fresh state.
2. At 250 ms, the prompt is displayed using the last cached state (or no Git
   pill if that repository has never completed a check).
3. The original check continues in the background. When it completes, the
   renderer notifies the active ZLE, redraws the prompt in place, and exits.
4. A fast renderer exits as soon as its initial prompt is delivered. Therefore
   there is no long-running process associated with an idle shell.
5. A 30-second hard ceiling kills a genuinely stuck Git process group.

While a slow check is active, subsequent prompts reuse the same worker and do
not start more Git processes. Requests for different repositories are
coalesced to the latest one. Consequently, one shell can have at most one Git
child, while separate shells remain independent. Closing the shell cancels and
reaps its active check. No network fetch is performed; ahead/behind is
calculated against the locally recorded upstream ref, just as `git status
--branch` reports it.

## Nix flake and Home Manager

Add the local checkout as an input to `/etc/nixos/flake.nix` while developing:

```nix
inputs.jafoprompt = {
  url = "path:/home/sean/aix/jafoprompt";
  inputs.nixpkgs.follows = "nixpkgs";
};
```

Include `jafoprompt` in the flake's `outputs` arguments, then import its Home
Manager module for each account that should use the Zsh prompt:

```nix
imports = [
  jafoprompt.homeManagerModules.default
  ./common-home.nix
  # ...
];

programs.jafoprompt.enable = true;
```

The module installs the package and sources its Zsh integration. Workers are
started and retired automatically by that integration.

When replacing the current setup, remove the Zsh `oh-my-posh init` expression
and the adjacent `_osc133_preexec`/`_osc133_precmd` block from
`common-home.nix`; jafoprompt supplies both the prompt and the OSC 133 marks.
The existing oh-my-posh Bash setup can remain unchanged.

For system-wide installation without Home Manager, import
`jafoprompt.nixosModules.default`, set `programs.jafoprompt.enable = true`, and
source `share/zsh/jafoprompt/jafoprompt.zsh` from the desired Zsh configuration.

## Development

The project has no third-party Go dependencies:

```console
go test ./...
go build ./cmd/jafoprompt
```

To try the working tree in a fresh interactive Zsh without rebuilding Nix:

```console
go build -o ./jafoprompt ./cmd/jafoprompt
JAFOPROMPT_BIN=$PWD/jafoprompt zsh -f
```

Then, inside that Zsh:

```zsh
source /home/sean/aix/jafoprompt/shell/jafoprompt.zsh
```

A Nerd Font must be selected in the terminal for the pill caps and Git branch
glyph to display correctly.

### Exercising the slow-Git path

An isolated wrapper can delay Git without changing the system installation:

```zsh
nix build
slow_root=$(mktemp -d)
real_git=$(command -v git)
mkdir -p "$slow_root/bin"
cat >"$slow_root/bin/git" <<EOF
#!/bin/sh
sleep 5
exec "$real_git" "\$@"
EOF
chmod +x "$slow_root/bin/git"

env PATH="$slow_root/bin:$PATH" \
  JAFOPROMPT_BIN="$PWD/result/bin/jafoprompt" \
  zsh -df
```

Source `shell/jafoprompt.zsh` inside that Zsh. The first Git result arrives
after five seconds. On later prompts, cached state appears at 250 ms and is
replaced after five seconds. `touch .jfp-slow-test` and then remove it to make
the delayed dirty-state redraw obvious. After exiting, remove `$slow_root`.
