# Rotina do casal para Windows

Programa Windows (instalador + aplicativo no mesmo `.exe`), feito em
Go com `github.com/jchv/go-webview2`. Planos, tarefas e compras do
casal, cada um com sua conta e conexão por código de convite.

Ao abrir, ele se instala em `%LOCALAPPDATA%\Programs\RotinaDoCasal`,
cria atalhos na área de trabalho e no menu Iniciar, registra a
desinstalação no Windows e abre na **janela própria do aplicativo
instalado** (título e ícone dele, presença na barra de tarefas,
janela única): sem site, sem barra de endereço e sem abrir Chrome,
Edge ou qualquer navegador. A tela fala com as contas e os dados por
uma ponte interna (`dispatchAPI` em `app/main.go`, ligada em
`app/window_windows.go`), sem rede.

A janela usa o componente WebView2 do próprio Windows (já vem no
Windows 11 e no Windows 10 atualizado). Se ele não estiver no PC, o
programa instala em silêncio com o instalador oficial da Microsoft
embutido e abre em seguida; se mesmo assim não der, mostra um aviso
em português. A sessão fica salva em
`%APPDATA%\RotinaDoCasal\sessao.json` para abrir já conectado.

Os dados (contas, espaço do casal, planos, tarefas e compras) ficam
em `%APPDATA%\RotinaDoCasal\dados.json`, separados da pasta do
programa — ou seja, neste PC, sem sincronizar com outros
computadores. Instalar uma versão nova por cima nunca apaga nem
substitui os dados; antes de atualizar, o instalador guarda uma
cópia em `dados-backup-antes-da-atualizacao.json`.

## Atualização automática (GitHub)

As versões novas são publicadas nas releases deste repositório,
`maluuluah/rotina-do-casal`. O programa já vem apontado para o feed
padrão, sem precisar configurar nada:

```
https://github.com/maluuluah/rotina-do-casal/releases/latest/download/update.json
```

Ele verifica ao abrir e pelo botão **Verificar atualização** (tela
Conta). Se houver versão maior, mostra o aviso com as notas e só
baixa depois da confirmação na tela. O instalador baixado é
conferido pelo tamanho e pelo SHA-256 do feed antes de qualquer
execução; se não bater, é descartado. Depois ele instala por cima,
preservando os dados, e reabre o programa atualizado.

O endereço pode ser trocado na tela **Conta → Versão e atualização**
(fica em `%APPDATA%\RotinaDoCasal\config.json`, campo `updateUrl`)
ou pela variável de ambiente `ROTINA_UPDATE_URL`. Apagar o valor
volta ao padrão do GitHub; o valor `off` desativa a verificação.
Endereços precisam ser `https` (`http` só é aceito para
`127.0.0.1`/`localhost`, para testes).

Formato do `update.json` de cada release:

```json
{
  "version": "1.2.0",
  "downloadUrl": "https://github.com/maluuluah/rotina-do-casal/releases/latest/download/Rotina-do-Casal-Instalador.exe",
  "sha256": "<64 caracteres hexadecimais: SHA-256 do instalador>",
  "size": 1234567,
  "notes": "O que mudou nesta versão"
}
```

### Publicando uma versão nova

A versão tem uma **fonte única**: o arquivo `app/VERSION`. O
programa lê esse arquivo embutido e o GitHub Actions lê o mesmo
arquivo. Para lançar uma versão:

1. Aumente o número em `app/VERSION` (ex.: de `1.2.0` para `1.2.1`).
2. Descreva a novidade em `app/notas-da-versao.txt`.
3. Envie para a branch `main`.

O workflow `.github/workflows/publicar-versao.yml` roda em
`windows-latest` com permissão `contents: write`, compila o
instalador a partir do código, gera o `update.json` (versão,
`downloadUrl`, `sha256`, `size` e `notes`) e cria ou atualiza a
release `v<versão>` com `Rotina-do-Casal-Instalador.exe` e
`update.json`. Se a release daquela versão já estiver completa,
ele não republica (para forçar, rode o workflow na mão marcando
`forcar_publicacao`). Criar a release não dispara o workflow de
novo, então não há loop.

O instalador oficial do WebView2 e o ícone não ficam no repositório
como binários: o workflow baixa o primeiro do endereço oficial da
Microsoft e gera o segundo com `scripts/gerar-icone.py`.

## Dados locais (sincronização online ficou para depois)

Nesta versão, as contas e os dados ficam salvos **neste PC**: cada
um tem sua conta e o convite conecta o par neste mesmo computador.
A sincronização online entre computadores foi deixada para depois
e **não faz parte desta versão** — nada aqui promete sincronizar
entre PCs. Quando ela for retomada, será uma versão nova, entregue
pela atualização automática acima.

## Gerando o instalador na mão

Normalmente quem compila é o GitHub Actions (acima). Para gerar
localmente, requer Go 1.23+, Python com Pillow (ícone) e a
ferramenta `goversioninfo`:

```sh
python scripts/gerar-icone.py
# Baixe o instalador oficial do WebView2 para app/ (se ainda não tiver):
# https://go.microsoft.com/fwlink/p/?LinkId=2124703
#   -> app/MicrosoftEdgeWebview2Setup.exe
cd app
go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
goversioninfo -64 -o resource_windows_amd64.syso versioninfo.json
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags="-s -w -H windowsgui" \
  -o ../Rotina-do-Casal-Instalador.exe .
```

Testes: `go test ./...` em `app/` cobre a ponte da janela (conta,
convite, par, planos, tarefas, compras, sessão ao reabrir), o feed
padrão de atualização do GitHub e a versão única em app/VERSION. Fora do Windows,
`go build -o /tmp/rotina .` roda em modo de teste servindo a mesma
lógica em `127.0.0.1:$ROTINA_PORT` (só desenvolvimento; o programa
do Windows não usa isso). `ROTINA_UPDATE_DRY_RUN=1` faz a
atualização baixar e conferir o hash sem executar o instalador
(só para testes).
