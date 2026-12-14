# Demo do kctoken com dados fictícios: Keycloak falso (demo/fakekc), config
# em diretório temporário e keyring isolado (serviço kctoken-demo).
#
#   vhs demo/demo.tape     (na raiz do repositório)
#
# Requer vhs, ttyd e ffmpeg. Usa o clipboard real, limpo logo depois.

Output demo/demo.gif

Require go
Require jq

Set Shell "bash"
Set FontSize 16
Set Width 1280
Set Height 780
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 55ms
Set CursorBlink false

Hide
Type "export DEMO=$(mktemp -d)" Enter
Type "export XDG_CONFIG_HOME=$DEMO KCTOKEN_KEYRING_SERVICE=kctoken-demo PATH=$DEMO/bin:$PATH PS1='\[\e[38;5;141m\]❯\[\e[0m\] '" Enter
Type "go build -o $DEMO/bin/kctoken . && go build -o $DEMO/bin/fakekc ./demo/fakekc && go run ./demo/seed" Enter
Type "($DEMO/bin/fakekc >/dev/null 2>&1 &); sleep 1; clear" Enter
Sleep 8s
Show

# --- TUI ---------------------------------------------------------------
Type "kctoken -clear-after 10s" Sleep 400ms Enter
Sleep 2s

# copiar o token do primeiro client
Enter
Sleep 2.5s

# inspecionar orders (dev): roles em forma de rota viram matriz
Down Sleep 600ms
Type "i"
Sleep 4.5s
Tab
Sleep 3s
Tab Sleep 800ms
Escape
Sleep 1s

# adicionar um client novo
Type "a" Sleep 800ms
Type "reports" Enter
Type "dev" Enter
Type "http://localhost:8180" Enter
Type "demo" Enter
Type "demo-reports" Enter
Enter
Type "reports-secret" Sleep 500ms Enter
Sleep 2s

# confirmar a escrita
Type "y"
Sleep 1.5s

# roles comuns viram etiquetas
Type "i"
Sleep 3.5s
Escape
Sleep 800ms

# filtrar por ambiente
Type "/" Sleep 400ms Type "hml" Sleep 1.2s Enter
Sleep 1.5s
Escape Sleep 800ms
Type "q"
Sleep 500ms
Hide
Type "clear" Enter
Show
Sleep 500ms

# --- CLI ---------------------------------------------------------------
Type "kctoken list" Sleep 400ms Enter
Sleep 2.5s
Type "kctoken get orders" Sleep 400ms Enter
Sleep 2s
Type "kctoken get hml/orders" Sleep 400ms Enter
Sleep 2.5s
Type `kctoken exec catalog -- sh -c 'echo "chamando a API com um token de ${#TOKEN} caracteres"'` Sleep 400ms Enter
Sleep 2.5s
Type "kctoken claims catalog | jq '.resource_access'" Sleep 400ms Enter
Sleep 4s

Hide
Type "go run ./demo/seed -clean; pkill -f $DEMO/bin/fakekc; rm -rf $DEMO; wl-copy --clear 2>/dev/null" Enter
Sleep 4s
