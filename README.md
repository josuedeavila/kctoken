# kctoken

TUI e CLI para guardar clients confidenciais do Keycloak com segurança e gerar tokens `client_credentials` sem sair do terminal. Os secrets ficam no keyring do sistema; o token vai para o clipboard (e é apagado depois de 45s), para o ambiente de um comando ou para o stdout. Feito em Go com [Bubble Tea](https://github.com/charmbracelet/bubbletea), [Bubbles](https://github.com/charmbracelet/bubbles), [Lip Gloss](https://github.com/charmbracelet/lipgloss) e [Huh](https://github.com/charmbracelet/huh).

![demo](demo/demo.gif)

## Download

**Binário pronto** (Linux, macOS e Windows, amd64 e arm64), na [página de releases](https://github.com/josuedeavila/kctoken/releases/latest). Exemplo no Linux:

```bash
curl -sL https://github.com/josuedeavila/kctoken/releases/latest/download/kctoken_linux_amd64.tar.gz | tar xz kctoken
sudo mv kctoken /usr/local/bin/
```

**Com Go** (1.27+):

```bash
go install github.com/josuedeavila/kctoken@latest
```

No Linux, o kctoken usa o Secret Service (gnome-keyring, KeePassXC…) para os secrets e `wl-copy`, `xclip` ou `xsel` para o clipboard.

## Uso

```bash
kctoken                               # TUI: a adiciona, enter copia o token, i inspeciona, ? ajuda
kctoken list                          # clients salvos
kctoken get meu-client                # copia o token para o clipboard
kctoken exec meu-client -- sh -c 'curl -H "Authorization: Bearer $TOKEN" https://api.example.com'
kctoken claims meu-client | jq .      # payload do token
kctoken request meu-client GET https://api.example.com/pedidos
kctoken request meu-client POST https://api.example.com/pedidos -d @pedido.json
kctoken help                          # todos os comandos e flags
```

O token fica em cache no keyring até faltar 1 minuto para expirar (`-fresh` pede um novo). Autocompletar: `source <(kctoken completion bash)` (ou `zsh`).

## Confirmação de escritas

- **TUI:** antes de salvar um client, mostra o que vai ser gravado (na edição, `antigo → novo`) e pede `y`. Remover também pede confirmação.
- **`kctoken request`:** GET, HEAD e OPTIONS seguem direto. Qualquer outro método mostra o método, a URL e o client e pede `y` no terminal antes de obter o token. Sem terminal (scripts, agentes), a chamada é recusada, a menos que se passe `-yes`. Métodos que alteram dados não seguem redirects. O corpo vai em `-d` (`@arquivo`, ou `@-` para ler do stdin), com `Content-Type: application/json` por padrão.

### Agentes (Claude Code)

`kctoken guard` é um hook `PreToolUse`: quando um agente vai rodar um comando que usa o kctoken para escrever, o Claude Code pede a sua aprovação, mesmo com `-yes`. Para ativar em todos os projetos, em `~/.claude/settings.json`:

```json
{
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "kctoken guard" }] }
    ]
  }
}
```

| Comando do agente | Hook |
|---|---|
| `list`, `claims`, `help`, `request` com GET/HEAD/OPTIONS | sem decisão (vale a permissão normal) |
| `request` com outro método | pede aprovação |
| `exec`, `get`, a TUI | pede aprovação: o token sai do controle do kctoken |

O hook lê a linha de comando, incluindo `sh -c '...'`, `$(...)` e pipes. É uma proteção contra engano, não um sandbox: um binário renomeado ou chamado por uma variável passa despercebido.
