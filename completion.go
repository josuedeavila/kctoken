package main

// Client names come from "kctoken list -q" (one per line, spaces allowed).

const bashCompletion = `# kctoken bash completion: source <(kctoken completion bash)
_kctoken() {
  local cur=${COMP_WORDS[COMP_CWORD]} i
  COMPREPLY=()
  if (( COMP_CWORD == 1 )); then
    mapfile -t COMPREPLY < <(compgen -W "get exec request claims list completion guard help" -- "$cur")
    return
  fi
  local cmd=${COMP_WORDS[1]}
  if [[ $cmd == exec ]]; then
    for (( i = 2; i < COMP_CWORD; i++ )); do
      if [[ ${COMP_WORDS[i]} == -- ]]; then
        mapfile -t COMPREPLY < <(compgen -c -- "$cur")
        return
      fi
    done
  fi
  local flags
  case $cmd in
    get) flags="-print -fresh -clear-after" ;;
    exec) flags="-fresh -env --" ;;
    claims) flags="-fresh" ;;
    request) flags="-d -H -yes -fresh GET POST PUT PATCH DELETE" ;;
    list) flags="-q" ;;
    completion) mapfile -t COMPREPLY < <(compgen -W "bash zsh" -- "$cur"); return ;;
    *) return ;;
  esac
  if [[ $cur == -* || $cmd == list ]]; then
    mapfile -t COMPREPLY < <(compgen -W "$flags" -- "$cur")
    return
  fi
  local name
  while IFS= read -r name; do
    [[ $name == "$cur"* ]] && COMPREPLY+=("$(printf '%q' "$name")")
  done < <(kctoken list -q 2>/dev/null)
}
complete -F _kctoken kctoken
`

const zshCompletion = `#compdef kctoken
# kctoken zsh completion: source <(kctoken completion zsh)
_kctoken() {
  local -a cmds names
  cmds=(
    'get:copia o token para o clipboard'
    'exec:roda um comando com o token no ambiente'
    'request:chama a API com o token (não-GET pede confirmação)'
    'claims:mostra o payload do token'
    'list:lista os clients'
    'completion:script de autocompletar'
    'guard:hook PreToolUse do Claude Code'
    'help:ajuda'
  )
  if (( CURRENT == 2 )); then
    _describe 'comando' cmds
    return
  fi
  local sep=${words[(i)--]}
  if [[ $words[2] == exec ]] && (( sep < CURRENT )); then
    shift $sep words
    (( CURRENT -= sep ))
    _normal
    return
  fi
  names=("${(@f)$(kctoken list -q 2>/dev/null)}")
  case $words[2] in
    get) _alternative 'flags:flag:(-print -fresh -clear-after)' 'clients:client:compadd -a names' ;;
    exec) _alternative 'flags:flag:(-fresh -env --)' 'clients:client:compadd -a names' ;;
    claims) _alternative 'flags:flag:(-fresh)' 'clients:client:compadd -a names' ;;
    request) _alternative 'flags:flag:(-d -H -yes -fresh)' 'methods:método:(GET POST PUT PATCH DELETE)' 'clients:client:compadd -a names' ;;
    list) _values 'flag' -q ;;
    completion) _values 'shell' bash zsh ;;
  esac
}
compdef _kctoken kctoken
`
