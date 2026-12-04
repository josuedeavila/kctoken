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
kctoken help                          # todos os comandos e flags
```

O token fica em cache no keyring até faltar 1 minuto para expirar (`-fresh` pede um novo). Autocompletar: `source <(kctoken completion bash)` (ou `zsh`).
