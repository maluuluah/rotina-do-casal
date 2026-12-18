package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Testa a ponte da janela do aplicativo (dispatchAPI) de ponta a
// ponta: criar conta, convite, par entrando, planos, tarefas,
// compras e sessão restaurada ao reabrir o programa.
func TestDispatchBridgeFlow(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("ROTINA_DATA_DIR", dir)
	defer os.Unsetenv("ROTINA_DATA_DIR")
	// Sem rede no teste: a verificação de atualização fica desligada.
	t.Setenv("ROTINA_UPDATE_URL", "off")
	db = DB{}
	sessions = map[string]string{}
	currentToken = ""
	loadDB()

	call := func(method, path, body string) (int, map[string]interface{}) {
		var env struct {
			Status int                    `json:"status"`
			Data   map[string]interface{} `json:"data"`
		}
		if err := json.Unmarshal([]byte(dispatchAPI(method, path, body)), &env); err != nil {
			t.Fatalf("%s %s: envelope inválido: %v", method, path, err)
		}
		return env.Status, env.Data
	}

	status, me := call("POST", "/api/register",
		`{"name":"Maria","email":"maria@exemplo.com","password":"segredo"}`)
	if status != 201 {
		t.Fatalf("register: status %d (%v)", status, me)
	}
	invite, _ := me["inviteCode"].(string)
	if len(invite) != 6 {
		t.Fatalf("inviteCode inesperado: %q", invite)
	}
	if _, err := os.Stat(filepath.Join(dir, "sessao.json")); err != nil {
		t.Fatalf("sessão não foi salva: %v", err)
	}

	if status, _ := call("POST", "/api/plans",
		`{"title":"Jantar de sexta","date":"2026-12-25"}`); status != 201 {
		t.Fatalf("criar plano: status %d", status)
	}
	if status, _ := call("POST", "/api/tasks",
		`{"title":"Lavar a louça","assignee":"ambos"}`); status != 201 {
		t.Fatalf("criar tarefa: status %d", status)
	}
	if status, _ := call("POST", "/api/shopping",
		`{"name":"Café","category":"Mercado","qty":"1","price":18.9}`); status != 201 {
		t.Fatalf("criar compra: status %d", status)
	}

	// Par entra com o convite, com a conta dele.
	call("POST", "/api/logout", `{}`)
	status, partner := call("POST", "/api/register",
		`{"name":"Par","email":"par@exemplo.com","password":"segredo","inviteCode":"`+invite+`"}`)
	if status != 201 || partner["partnerName"] != "Maria" {
		t.Fatalf("par com convite: status %d (%v)", status, partner)
	}
	status, state := call("GET", "/api/state", "")
	if status != 200 {
		t.Fatalf("state: status %d", status)
	}
	for _, key := range []string{"plans", "tasks", "shopping"} {
		items, _ := state[key].([]interface{})
		if len(items) != 1 {
			t.Fatalf("state.%s: esperava 1 item, veio %v", key, state[key])
		}
	}

	// Reabrir o programa: sessão restaurada do disco.
	sessions = map[string]string{}
	currentToken = ""
	db = DB{}
	loadDB()
	status, me = call("GET", "/api/me", "")
	if status != 200 || me["name"] != "Par" {
		t.Fatalf("sessão restaurada: status %d (%v)", status, me)
	}

	// Atualização: versão presente; desligada no teste, nada quebra.
	status, version := call("GET", "/api/version", "")
	if status != 200 || version["version"] != appVersion {
		t.Fatalf("version: status %d (%v)", status, version)
	}
	status, check := call("POST", "/api/update/check", `{}`)
	if status != 200 || check["updateAvailable"] != false ||
		check["enabled"] != false {
		t.Fatalf("update check: status %d (%v)", status, check)
	}
}

// O feed padrão é o update.json das releases do GitHub, a versão vem
// do arquivo VERSION (fonte única) e só um endereço próprio salvo ou
// a variável de ambiente mudam isso; "off" desativa.
func TestDefaultUpdateFeedAndVersion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ROTINA_DATA_DIR", dir)
	t.Setenv("ROTINA_UPDATE_URL", "")

	const wantFeed = "https://github.com/maluuluah/rotina-do-casal/releases/latest/download/update.json"
	if defaultUpdateFeedURL != wantFeed {
		t.Fatalf("feed padrão inesperado: %q", defaultUpdateFeedURL)
	}
	if got := updateFeedURL(); got != wantFeed {
		t.Fatalf("sem configuração devia usar o GitHub, veio %q", got)
	}
	if compareVersions(appVersion, "1.1.0") <= 0 {
		t.Fatalf("versão %q devia ser maior que 1.1.0", appVersion)
	}

	os.WriteFile(filepath.Join(dir, "config.json"),
		[]byte(`{"updateUrl":"https://exemplo.com/update.json"}`), 0600)
	if got := updateFeedURL(); got != "https://exemplo.com/update.json" {
		t.Fatalf("endereço salvo devia valer, veio %q", got)
	}
	os.WriteFile(filepath.Join(dir, "config.json"),
		[]byte(`{"updateUrl":""}`), 0600)
	if got := updateFeedURL(); got != wantFeed {
		t.Fatalf("endereço vazio devia voltar ao GitHub, veio %q", got)
	}
	t.Setenv("ROTINA_UPDATE_URL", "off")
	if got := updateFeedURL(); got != "" {
		t.Fatalf("off devia desativar, veio %q", got)
	}
}
