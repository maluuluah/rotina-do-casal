package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// A versão do programa tem uma fonte única: o arquivo VERSION nesta
// pasta. O programa lê esse arquivo embutido, e o GitHub Actions
// (.github/workflows/publicar-versao.yml) lê o mesmo arquivo para
// compilar o instalador, gerar o update.json e publicar a release
// v<versão>. Para lançar uma versão nova, aumente o número no
// VERSION (e ajuste notas-da-versao.txt) e envie para a branch main.
// O instalador novo pode ser instalado por cima do anterior: os
// dados ficam separados, na pasta de dados do usuário, e nunca são
// apagados pela instalação/atualização.
//
//go:embed VERSION
var versionFile string

var appVersion = strings.TrimSpace(versionFile)

// defaultUpdateFeedURL é o endereço padrão das atualizações: o
// update.json da release mais recente do repositório público do
// programa no GitHub. É esse endereço que o programa consulta ao
// abrir e no botão "Verificar atualização", sem precisar configurar
// nada neste PC.
const defaultUpdateFeedURL = "https://github.com/maluuluah/rotina-do-casal/releases/latest/download/update.json"

// Manifesto esperado no endereço de feed (JSON), gerado pelo
// GitHub Actions a cada release:
//
//	{
//	  "version": "1.2.0",
//	  "downloadUrl": "https://github.com/maluuluah/rotina-do-casal/releases/latest/download/Rotina-do-Casal-Instalador.exe",
//	  "sha256": "<64 caracteres hexadecimais do instalador>",
//	  "notes": "O que mudou nesta versão",
//	  "size": 1234567
//	}
//
// "size" é opcional. Sem "sha256" válido o programa se recusa a
// baixar/executar a atualização.
type updateManifest struct {
	Version     string `json:"version"`
	DownloadURL string `json:"downloadUrl"`
	SHA256      string `json:"sha256"`
	Notes       string `json:"notes"`
	Size        int64  `json:"size"`
}

// updateFeedURL devolve o endereço do feed de atualização. Por
// padrão é o update.json das releases do GitHub
// (defaultUpdateFeedURL). Só muda se houver um endereço próprio
// salvo pela tela Conta (config.json na pasta de dados) ou na
// variável de ambiente ROTINA_UPDATE_URL, que tem prioridade. O
// valor "off" em qualquer um dos dois desativa a verificação
// (usado nos testes); apagar o valor volta ao padrão do GitHub.
func updateFeedURL() string {
	if u := strings.TrimSpace(os.Getenv("ROTINA_UPDATE_URL")); u != "" {
		if strings.EqualFold(u, "off") {
			return ""
		}
		return u
	}
	data, err := os.ReadFile(filepath.Join(dataDir(), "config.json"))
	if err == nil {
		var cfg struct {
			UpdateURL string `json:"updateUrl"`
		}
		if json.Unmarshal(data, &cfg) == nil {
			if u := strings.TrimSpace(cfg.UpdateURL); u != "" {
				if strings.EqualFold(u, "off") {
					return ""
				}
				return u
			}
		}
	}
	return defaultUpdateFeedURL
}

func validUpdateURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	// http só para teste local, nunca para um feed de verdade.
	return u.Scheme == "http" &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
}

func compareVersions(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var na, nb int
		if i < len(pa) {
			na, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			nb, _ = strconv.Atoi(pb[i])
		}
		if na != nb {
			if na > nb {
				return 1
			}
			return -1
		}
	}
	return 0
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// fetchManifest busca e valida o manifesto somente do feed configurado.
func fetchManifest() (*updateManifest, error) {
	feed := updateFeedURL()
	if feed == "" {
		return nil, errors.New("sem-feed")
	}
	if !validUpdateURL(feed) {
		return nil, errors.New("O endereço de atualização configurado não é válido (precisa ser https).")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, feed, nil)
	if err != nil {
		return nil, errors.New("O endereço de atualização configurado não é válido (precisa ser https).")
	}
	req.Header.Set("User-Agent", "RotinaDoCasal/"+appVersion)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Não consegui verificar agora. Confira sua internet e tente de novo.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("O endereço de atualização respondeu com erro (%d).", resp.StatusCode)
	}
	var info updateManifest
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil ||
		info.Version == "" {
		return nil, errors.New("A resposta de atualização veio incompleta.")
	}
	return &info, nil
}

func handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]interface{}{
		"version":       appVersion,
		"updateEnabled": updateFeedURL() != "",
	})
}

func handleUpdateConfigGet(w http.ResponseWriter, r *http.Request) {
	if u := requireUser(w, r); u == nil {
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"version":          appVersion,
		"updateUrl":        updateFeedURL(),
		"defaultUpdateUrl": defaultUpdateFeedURL,
		"fromEnv":          os.Getenv("ROTINA_UPDATE_URL") != "",
	})
}

func handleUpdateConfigSet(w http.ResponseWriter, r *http.Request) {
	if u := requireUser(w, r); u == nil {
		return
	}
	var in struct {
		UpdateURL string `json:"updateUrl"`
	}
	decode(r, &in)
	in.UpdateURL = strings.TrimSpace(in.UpdateURL)
	if in.UpdateURL != "" && !strings.EqualFold(in.UpdateURL, "off") &&
		!validUpdateURL(in.UpdateURL) {
		writeErr(w, 400, "Endereço inválido: precisa ser um endereço https do feed de atualização.")
		return
	}
	dir := dataDir()
	os.MkdirAll(dir, 0755)
	data, _ := json.MarshalIndent(map[string]string{"updateUrl": in.UpdateURL}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		writeErr(w, 500, "Não consegui salvar a configuração neste PC.")
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"version": appVersion, "updateUrl": updateFeedURL(),
		"defaultUpdateUrl": defaultUpdateFeedURL,
	})
}

func handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if u := requireUser(w, r); u == nil {
		return
	}
	if updateFeedURL() == "" {
		writeJSON(w, 200, map[string]interface{}{
			"enabled":         false,
			"version":         appVersion,
			"updateAvailable": false,
			"message": "A atualização automática está desativada " +
				"neste PC. Para voltar a receber as versões novas " +
				"do GitHub, apague o endereço salvo aqui na tela " +
				"Conta e salve. Instalar uma versão nova por cima " +
				"mantém suas contas, planos, tarefas e compras.",
		})
		return
	}
	info, err := fetchManifest()
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	available := compareVersions(info.Version, appVersion) > 0
	writeJSON(w, 200, map[string]interface{}{
		"enabled":         true,
		"version":         appVersion,
		"latestVersion":   info.Version,
		"updateAvailable": available,
		"notes":           info.Notes,
		"canInstall": available && validUpdateURL(info.DownloadURL) &&
			sha256Pattern.MatchString(info.SHA256),
	})
}

// handleUpdateInstall baixa o instalador novo somente do feed
// configurado (buscado de novo aqui, sem confiar em endereço vindo da
// tela), confere o SHA-256 antes de executar qualquer coisa e só
// então abre o instalador, que instala por cima preservando os dados.
// A confirmação de fechar/instalar é pedida na tela antes desta chamada.
func handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	if u := requireUser(w, r); u == nil {
		return
	}
	info, err := fetchManifest()
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if compareVersions(info.Version, appVersion) <= 0 {
		writeErr(w, 409, "Você já está na versão mais recente ("+appVersion+").")
		return
	}
	if !validUpdateURL(info.DownloadURL) {
		writeErr(w, 502, "O feed não traz um endereço https válido para baixar a atualização.")
		return
	}
	if !sha256Pattern.MatchString(info.SHA256) {
		writeErr(w, 502, "O feed não traz o código de integridade (SHA-256) da atualização, então ela não será baixada.")
		return
	}
	path, err := downloadAndVerify(info)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if os.Getenv("ROTINA_UPDATE_DRY_RUN") == "1" {
		// Usado só nos testes: baixa e confere, sem executar.
		writeJSON(w, 200, map[string]interface{}{
			"ok": true, "dryRun": true, "version": info.Version,
			"sha256": strings.ToLower(info.SHA256),
		})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"ok": true, "version": info.Version,
		"message": "Atualização baixada e conferida. O programa vai fechar e reabrir já atualizado; seus dados são mantidos.",
	})
	go func() {
		time.Sleep(800 * time.Millisecond)
		if runtime.GOOS == "windows" {
			exec.Command(path).Start()
			time.Sleep(300 * time.Millisecond)
			os.Exit(0)
		}
	}()
}

func downloadAndVerify(info *updateManifest) (string, error) {
	client := &http.Client{Timeout: 5 * time.Minute}
	req, err := http.NewRequest(http.MethodGet, info.DownloadURL, nil)
	if err != nil {
		return "", errors.New("O feed não traz um endereço https válido para baixar a atualização.")
	}
	req.Header.Set("User-Agent", "RotinaDoCasal/"+appVersion)
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("Não consegui baixar a atualização. Confira sua internet e tente de novo.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("O download da atualização respondeu com erro (%d).", resp.StatusCode)
	}
	dir := filepath.Join(dataDir(), "updates")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", errors.New("Não consegui preparar a pasta da atualização neste PC.")
	}
	safeVersion := regexp.MustCompile(`[^0-9A-Za-z.\-]`).ReplaceAllString(info.Version, "")
	path := filepath.Join(dir, "Rotina-do-Casal-Instalador-"+safeVersion+".exe")
	tmp := path + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return "", errors.New("Não consegui salvar a atualização neste PC.")
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(out, hash),
		io.LimitReader(resp.Body, 200<<20))
	out.Close()
	if err != nil {
		os.Remove(tmp)
		return "", errors.New("O download da atualização foi interrompido. Tente de novo.")
	}
	if info.Size > 0 && written != info.Size {
		os.Remove(tmp)
		return "", errors.New("A atualização baixada veio com tamanho diferente do esperado e foi descartada.")
	}
	got := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(got, info.SHA256) {
		os.Remove(tmp)
		return "", errors.New("A atualização baixada não passou na conferência de integridade (SHA-256) e foi descartada sem ser executada.")
	}
	head := make([]byte, 2)
	if f, err := os.Open(tmp); err == nil {
		f.Read(head)
		f.Close()
	}
	if string(head) != "MZ" {
		os.Remove(tmp)
		return "", errors.New("O arquivo baixado não é um programa do Windows e foi descartado.")
	}
	os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		return "", errors.New("Não consegui finalizar a atualização neste PC.")
	}
	return path, nil
}
