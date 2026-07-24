# jafoprompt zsh integration. This file is sourced, not executed.

# Support re-sourcing during development without stacking hooks or widgets.
if (( $+functions[_jfp_unload] )); then
  _jfp_unload
fi

typeset -g _jfp_executable="${JAFOPROMPT_BIN:-@jafoprompt@}"
if [[ ! -x "$_jfp_executable" ]]; then
  _jfp_executable="${commands[jafoprompt]:-jafoprompt}"
fi
typeset -gi _jfp_fd_in=-1 _jfp_fd_out=-1 _jfp_pid=0 _jfp_cycle=0
typeset -gi _jfp_status=0 _jfp_duration_ms=-1 _jfp_accepting=0
typeset -g _jfp_start_ms='' _jfp_primary_prompt='' _jfp_transient_prompt=''
typeset -g _jfp_git_cache=''

export ZLE_RPROMPT_INDENT=0
setopt PROMPT_PERCENT
unsetopt PROMPT_SUBST PROMPT_BANG

zmodload zsh/datetime 2>/dev/null
autoload -Uz add-zsh-hook

function _jfp_now_ms() {
  if (( ${+epochtime} )); then
    local -a now=("${epochtime[@]}")
    REPLY=$((now[1] * 1000 + now[2] / 1000000))
  else
    REPLY=$((EPOCHSECONDS * 1000))
  fi
}

function _jfp_stop() {
  [[ $_jfp_fd_out -ge 0 ]] && zle -F $_jfp_fd_out 2>/dev/null
  [[ $_jfp_fd_in -ge 0 ]] && eval "exec {_jfp_fd_in}>&-" 2>/dev/null
  [[ $_jfp_fd_out -ge 0 ]] && eval "exec {_jfp_fd_out}<&-" 2>/dev/null
  _jfp_fd_in=-1
  _jfp_fd_out=-1
  _jfp_pid=0
}

function _jfp_start() {
  _jfp_stop
  setopt localoptions no_monitor
  coproc "$_jfp_executable" serve 2>/dev/null
  [[ $? -eq 0 ]] || return 1
  _jfp_pid=$!
  { exec {_jfp_fd_out}<&p {_jfp_fd_in}>&p } 2>/dev/null
  if [[ $_jfp_fd_in -lt 0 || $_jfp_fd_out -lt 0 ]]; then
    _jfp_stop
    return 1
  fi
  disown %+ 2>/dev/null
  zle -F $_jfp_fd_out _jfp_async_handler 2>/dev/null
}

function _jfp_json_escape() {
  local value=$1
  value=${value//\\/\\\\}
  value=${value//\"/\\\"}
  value=${value//$'\n'/\\n}
  value=${value//$'\r'/\\r}
  value=${value//$'\t'/\\t}
  REPLY=${value//[[:cntrl:]]/}
}

function _jfp_send_render() {
  setopt localoptions localtraps
  trap '' PIPE
  [[ $_jfp_pid -gt 0 ]] || return 1
  kill -0 $_jfp_pid 2>/dev/null || return 1
  _jfp_json_escape "$PWD"
  local json='{"command":"render"'
  json+=',"id":'$_jfp_cycle
  json+=',"cwd":"'$REPLY'"'
  json+=',"status":'$_jfp_status
  json+=',"duration_ms":'$_jfp_duration_ms
  json+=',"columns":'${COLUMNS:-0}
  json+=',"git_cache":"'$_jfp_git_cache'"'
  json+='}'
  print -r -u $_jfp_fd_in -- "$json" 2>/dev/null
}

function _jfp_apply_primary() {
  _jfp_primary_prompt=$1
  PROMPT=$_jfp_primary_prompt
  if [[ "$TERM_PROGRAM" == 'WezTerm' || -n "$WEZTERM_PANE" ]]; then
    PROMPT+=$'%{\e]133;B\a%}'
  fi
}

function _jfp_apply_record() {
  local record=$1 redraw=${2:-0}
  local id=${record%%$'\x1f'*}
  [[ $id == $_jfp_cycle ]] || return 1
  local payload=${record#*$'\x1f'}
  local kind=${payload[1]}
  payload=${payload[2,-1]}
  case $kind in
    C) _jfp_git_cache=$payload ;;
    E)
      # A fast check sends this with its initial prompt. A slow worker sends
      # it after the asynchronous refresh. Closing the pipes lets the lazy
      # per-shell worker exit; the opaque Git cache remains in this shell.
      _jfp_stop
      ;;
    P)
      _jfp_apply_primary "$payload"
      if (( redraw && !_jfp_accepting )); then
        zle reset-prompt 2>/dev/null
      fi
      ;;
    R) RPROMPT=$payload ;;
    T) _jfp_transient_prompt=$payload ;;
  esac
}

function _jfp_render() {
  if [[ $_jfp_fd_in -lt 0 ]] && ! _jfp_start; then
    return 1
  fi
  if ! _jfp_send_render; then
    _jfp_start || return 1
    _jfp_send_render || return 1
  fi

  local record
  while true; do
    if ! IFS= read -r -u $_jfp_fd_out -d $'\0' -t 2 record; then
      _jfp_stop
      return 1
    fi
    local id=${record%%$'\x1f'*}
    [[ $id == $_jfp_cycle ]] || continue
    _jfp_apply_record "$record" 0
    local payload=${record#*$'\x1f'}
    [[ ${payload[1]} == P ]] && return 0
  done
}

function _jfp_async_handler() {
  local fd=$1 record
  if ! IFS= read -r -u $fd -d $'\0' record 2>/dev/null; then
    if [[ -z $record && $_jfp_fd_out -eq $fd ]]; then
      _jfp_stop
    fi
    return 0
  fi
  _jfp_apply_record "$record" 1
}

function _jfp_fallback_prompt() {
  _jfp_primary_prompt=$'%F{#3B4252}\ue0b6%f%K{#3B4252}%F{#ECEFF4} %~ %f%k%F{#3B4252}\ue0b4%f\n%F{#88C0D0}\ue0b6%f%K{#88C0D0}%F{#2E3440} \u276f %f%k%F{#88C0D0}\ue0b4%f '
  _jfp_transient_prompt=$'%F{#88C0D0}\ue0b6%f%K{#88C0D0}%F{#2E3440} \u276f %f%k%F{#88C0D0}\ue0b4%f '
  _jfp_apply_primary "$_jfp_primary_prompt"
  RPROMPT=''
}

function _jfp_preexec() {
  if [[ "$TERM_PROGRAM" == 'WezTerm' || -n "$WEZTERM_PANE" ]]; then
    printf '\e]133;C\a'
  fi
  _jfp_now_ms
  _jfp_start_ms=$REPLY
}

function _jfp_precmd() {
  _jfp_status=$?
  _jfp_duration_ms=-1
  if [[ -n $_jfp_start_ms ]]; then
    _jfp_now_ms
    _jfp_duration_ms=$((REPLY - _jfp_start_ms))
  fi
  _jfp_start_ms=''
  _jfp_accepting=0
  (( _jfp_cycle++ ))
  _jfp_transient_prompt=''

  if [[ "$TERM_PROGRAM" == 'WezTerm' || -n "$WEZTERM_PANE" ]]; then
    printf '\e]133;D\a\e]133;A\a'
  fi
  _jfp_render || _jfp_fallback_prompt
}

function _jfp_zle_line_init() {
  [[ $CONTEXT == start ]] || return 0
  (( $+zle_bracketed_paste )) && print -r -n - $zle_bracketed_paste[1]
  zle .recursive-edit
  local -i ret=$?
  (( $+zle_bracketed_paste )) && print -r -n - $zle_bracketed_paste[2]

  _jfp_accepting=1
  if [[ -n $_jfp_transient_prompt ]]; then
    PROMPT=$_jfp_transient_prompt
    RPROMPT=''
    zle .reset-prompt
  fi
  if (( ret )); then
    zle .send-break
  fi
  [[ $KEYS == $'\4' ]] && exit
  zle .accept-line
  return $ret
}

function _jfp_decorated_zle_line_init() {
  zle ._jfp_original_zle_line_init -- "$@" 2>/dev/null
  _jfp_zle_line_init "$@"
}

function _jfp_exit() {
  setopt localoptions localtraps
  trap '' PIPE
  [[ $_jfp_fd_in -ge 0 ]] && print -r -u $_jfp_fd_in -- '{"command":"quit"}' 2>/dev/null
  _jfp_stop
}

function _jfp_unload() {
  add-zsh-hook -d precmd _jfp_precmd 2>/dev/null
  add-zsh-hook -d preexec _jfp_preexec 2>/dev/null
  if [[ ${widgets[zle-line-init]:-} == user:_jfp_decorated_zle_line_init ]]; then
    zle -A ._jfp_original_zle_line_init zle-line-init 2>/dev/null
    zle -D ._jfp_original_zle_line_init 2>/dev/null
  elif [[ ${widgets[zle-line-init]:-} == user:_jfp_zle_line_init ]]; then
    zle -D zle-line-init 2>/dev/null
  fi
  zshexit_functions=(${zshexit_functions:#_jfp_exit})
  _jfp_exit
}

add-zsh-hook precmd _jfp_precmd
add-zsh-hook preexec _jfp_preexec
# Exit status is read from $? at precmd entry, so this hook must run before a
# hook that executes another command. preexec goes first as well so timing and
# OSC output-start begin at the command boundary rather than after other hooks.
precmd_functions=(_jfp_precmd ${precmd_functions:#_jfp_precmd})
preexec_functions=(_jfp_preexec ${preexec_functions:#_jfp_preexec})
zshexit_functions+=(_jfp_exit)

if [[ -n ${widgets[zle-line-init]:-} ]]; then
  zle -A zle-line-init ._jfp_original_zle_line_init
  zle -N zle-line-init _jfp_decorated_zle_line_init
else
  zle -N zle-line-init _jfp_zle_line_init
fi
