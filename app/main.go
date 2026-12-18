package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var indexHTML []byte

type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Salt     string `json:"salt"`
	PassHash string `json:"passHash"`
	SpaceID  string `json:"spaceId"`
}
type Space struct {
	ID         string   `json:"id"`
	InviteCode string   `json:"inviteCode"`
	MemberIDs  []string `json:"memberIds"`
}
type Plan struct {
	ID      string `json:"id"`
	SpaceID string `json:"spaceId"`
	Title   string `json:"title"`
	Date    string `json:"date"`
	Time    string `json:"time"`
	Place   string `json:"place"`
	Notes   string `json:"notes"`
	Done    bool   `json:"done"`
	Created int64  `json:"created"`
}
type Task struct {
	ID       string `json:"id"`
	SpaceID  string `json:"spaceId"`
	Title    string `json:"title"`
	Assignee string `json:"assignee"`
	Due      string `json:"due"`
	Done     bool   `json:"done"`
	Created  int64  `json:"created"`
}
type ShopItem struct {
	ID       string  `json:"id"`
	SpaceID  string  `json:"spaceId"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Qty      string  `json:"qty"`
	Price    float64 `json:"price"`
	Bought   bool    `json:"bought"`
	Created  int64   `json:"created"`
}
type DB struct {
	Users    []User     `json:"users"`
	Spaces   []Space    `json:"spaces"`
	Plans    []Plan     `json:"plans"`
	Tasks    []Task     `json:"tasks"`
	Shopping []ShopItem `json:"shopping"`
}

var (
	mu           sync.Mutex
	db           DB
	dbPath       string
	sessions     = map[string]string{}
	currentToken string
	dispatchMu   sync.Mutex
)

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
func newInviteCode() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	rand.Read(b)
	out := make([]byte, 6)
	for i, v := range b {
		out[i] = chars[int(v)%len(chars)]
	}
	return string(out)
}
func hashPassword(salt, password string) string {
	h := sha256.Sum256([]byte(salt + ":" + password))
	for i := 0; i < 100000; i++ {
		h = sha256.Sum256(h[:])
	}
	return hex.EncodeToString(h[:])
}
func dataDir() string {
	if d := os.Getenv("ROTINA_DATA_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "RotinaDoCasal")
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "RotinaDoCasal")
}
func loadDB() {
	dir := dataDir()
	os.MkdirAll(dir, 0755)
	dbPath = filepath.Join(dir, "dados.json")
	data, err := os.ReadFile(dbPath)
	if err == nil {
		json.Unmarshal(data, &db)
	}
	if db.Users == nil {
		db.Users = []User{}
	}
	if db.Spaces == nil {
		db.Spaces = []Space{}
	}
	if db.Plans == nil {
		db.Plans = []Plan{}
	}
	if db.Tasks == nil {
		db.Tasks = []Task{}
	}
	if db.Shopping == nil {
		db.Shopping = []ShopItem{}
	}
	restoreSession()
}

// A sessão fica salva neste PC para o programa abrir já conectado,
// como um aplicativo de verdade, sem pedir login toda vez.
func sessionPath() string {
	return filepath.Join(dataDir(), "sessao.json")
}
func restoreSession() {
	data, err := os.ReadFile(sessionPath())
	if err != nil {
		return
	}
	var s struct {
		Token  string `json:"token"`
		UserID string `json:"userId"`
	}
	if json.Unmarshal(data, &s) != nil || s.Token == "" {
		return
	}
	if findUser(s.UserID) != nil {
		sessions[s.Token] = s.UserID
		currentToken = s.Token
	}
}
func persistSession(token, userID string) {
	data, _ := json.Marshal(map[string]string{"token": token, "userId": userID})
	os.WriteFile(sessionPath(), data, 0600)
}
func saveDB() error {
	data, err := json.MarshalIndent(db, "", "  ")
	if err != nil {
		return err
	}
	tmp := dbPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, dbPath)
}
func findUser(id string) *User {
	for i := range db.Users {
		if db.Users[i].ID == id {
			return &db.Users[i]
		}
	}
	return nil
}
func findSpace(id string) *Space {
	for i := range db.Spaces {
		if db.Spaces[i].ID == id {
			return &db.Spaces[i]
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
func decode(r *http.Request, v interface{}) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}
func currentUser(r *http.Request) *User {
	c, err := r.Cookie("rotina_session")
	if err != nil {
		return nil
	}
	uid, ok := sessions[c.Value]
	if !ok {
		return nil
	}
	return findUser(uid)
}
func startSession(w http.ResponseWriter, userID string) {
	token := randHex(32)
	sessions[token] = userID
	currentToken = token
	persistSession(token, userID)
	http.SetCookie(w, &http.Cookie{
		Name: "rotina_session", Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: 60 * 60 * 24 * 30,
	})
}
func mePayload(u *User) map[string]interface{} {
	space := findSpace(u.SpaceID)
	partnerName := ""
	members := 1
	invite := ""
	if space != nil {
		invite = space.InviteCode
		members = len(space.MemberIDs)
		for _, id := range space.MemberIDs {
			if id != u.ID {
				if p := findUser(id); p != nil {
					partnerName = p.Name
				}
			}
		}
	}
	return map[string]interface{}{
		"id": u.ID, "name": u.Name, "email": u.Email,
		"partnerName": partnerName, "members": members,
		"inviteCode": invite,
	}
}

func handleRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string `json:"name"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		InviteCode string `json:"inviteCode"`
	}
	if decode(r, &in) != nil {
		writeErr(w, 400, "Dados inválidos.")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.InviteCode = strings.ToUpper(strings.TrimSpace(in.InviteCode))
	if in.Name == "" || !strings.Contains(in.Email, "@") {
		writeErr(w, 400, "Preencha seu nome e um e-mail válido.")
		return
	}
	if len(in.Password) < 4 {
		writeErr(w, 400, "A senha precisa ter pelo menos 4 caracteres.")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for _, u := range db.Users {
		if u.Email == in.Email {
			writeErr(w, 409, "Já existe uma conta com esse e-mail neste PC. Use “Já tenho conta”.")
			return
		}
	}
	var space *Space
	if in.InviteCode != "" {
		for i := range db.Spaces {
			if db.Spaces[i].InviteCode == in.InviteCode {
				space = &db.Spaces[i]
			}
		}
		if space == nil {
			writeErr(w, 404, "Código de convite não encontrado neste PC. Confira o código.")
			return
		}
		if len(space.MemberIDs) >= 2 {
			writeErr(w, 409, "Esse espaço já tem duas pessoas.")
			return
		}
	} else {
		db.Spaces = append(db.Spaces, Space{ID: randHex(8), InviteCode: newInviteCode()})
		space = &db.Spaces[len(db.Spaces)-1]
	}
	salt := randHex(16)
	user := User{
		ID: randHex(8), Name: in.Name, Email: in.Email, Salt: salt,
		PassHash: hashPassword(salt, in.Password), SpaceID: space.ID,
	}
	db.Users = append(db.Users, user)
	space.MemberIDs = append(space.MemberIDs, user.ID)
	if err := saveDB(); err != nil {
		writeErr(w, 500, "Não consegui salvar neste PC.")
		return
	}
	startSession(w, user.ID)
	writeJSON(w, 201, mePayload(&user))
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if decode(r, &in) != nil {
		writeErr(w, 400, "Dados inválidos.")
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Users {
		u := &db.Users[i]
		if u.Email == in.Email {
			got := hashPassword(u.Salt, in.Password)
			if subtle.ConstantTimeCompare([]byte(got), []byte(u.PassHash)) == 1 {
				startSession(w, u.ID)
				writeJSON(w, 200, mePayload(u))
				return
			}
			break
		}
	}
	writeErr(w, 401, "E-mail ou senha não conferem neste PC.")
}
func handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("rotina_session"); err == nil {
		mu.Lock()
		delete(sessions, c.Value)
		mu.Unlock()
	}
	currentToken = ""
	os.Remove(sessionPath())
	http.SetCookie(w, &http.Cookie{Name: "rotina_session", Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func requireUser(w http.ResponseWriter, r *http.Request) *User {
	mu.Lock()
	defer mu.Unlock()
	u := currentUser(r)
	if u == nil {
		writeErr(w, 401, "Entre na sua conta para continuar.")
		return nil
	}
	cp := *u
	return &cp
}

func handleMe(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	real := findUser(u.ID)
	writeJSON(w, 200, mePayload(real))
}
func handleProfile(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	decode(r, &in)
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeErr(w, 400, "O nome não pode ficar vazio.")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	real := findUser(u.ID)
	real.Name = in.Name
	saveDB()
	writeJSON(w, 200, mePayload(real))
}
func handleNewInvite(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	space := findSpace(u.SpaceID)
	if space != nil {
		space.InviteCode = newInviteCode()
		saveDB()
	}
	writeJSON(w, 200, mePayload(findUser(u.ID)))
}
func handleState(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	plans := []Plan{}
	tasks := []Task{}
	shop := []ShopItem{}
	for _, p := range db.Plans {
		if p.SpaceID == u.SpaceID {
			plans = append(plans, p)
		}
	}
	for _, t := range db.Tasks {
		if t.SpaceID == u.SpaceID {
			tasks = append(tasks, t)
		}
	}
	for _, s := range db.Shopping {
		if s.SpaceID == u.SpaceID {
			shop = append(shop, s)
		}
	}
	sort.Slice(plans, func(i, j int) bool {
		return plans[i].Date+plans[i].Time < plans[j].Date+plans[j].Time
	})
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].Done != tasks[j].Done {
			return !tasks[i].Done
		}
		return tasks[i].Due < tasks[j].Due
	})
	sort.Slice(shop, func(i, j int) bool {
		if shop[i].Bought != shop[j].Bought {
			return !shop[i].Bought
		}
		return shop[i].Category < shop[j].Category
	})
	writeJSON(w, 200, map[string]interface{}{
		"plans": plans, "tasks": tasks, "shopping": shop,
	})
}

func handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in Plan
	decode(r, &in)
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		writeErr(w, 400, "Dê um nome ao plano.")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	in.ID = randHex(8)
	in.SpaceID = u.SpaceID
	in.Created = time.Now().Unix()
	db.Plans = append(db.Plans, in)
	saveDB()
	writeJSON(w, 201, in)
}
func handleUpdatePlan(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in Plan
	decode(r, &in)
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Plans {
		if db.Plans[i].ID == r.PathValue("id") && db.Plans[i].SpaceID == u.SpaceID {
			keep := db.Plans[i]
			in.ID, in.SpaceID, in.Created = keep.ID, keep.SpaceID, keep.Created
			if strings.TrimSpace(in.Title) == "" {
				in.Title = keep.Title
			}
			db.Plans[i] = in
			saveDB()
			writeJSON(w, 200, in)
			return
		}
	}
	writeErr(w, 404, "Plano não encontrado.")
}
func handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Plans {
		if db.Plans[i].ID == r.PathValue("id") && db.Plans[i].SpaceID == u.SpaceID {
			db.Plans = append(db.Plans[:i], db.Plans[i+1:]...)
			saveDB()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	writeErr(w, 404, "Plano não encontrado.")
}

func handleCreateTask(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in Task
	decode(r, &in)
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		writeErr(w, 400, "Escreva a tarefa.")
		return
	}
	if in.Assignee == "" {
		in.Assignee = "ambos"
	}
	mu.Lock()
	defer mu.Unlock()
	in.ID = randHex(8)
	in.SpaceID = u.SpaceID
	in.Created = time.Now().Unix()
	db.Tasks = append(db.Tasks, in)
	saveDB()
	writeJSON(w, 201, in)
}
func handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in Task
	decode(r, &in)
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Tasks {
		if db.Tasks[i].ID == r.PathValue("id") && db.Tasks[i].SpaceID == u.SpaceID {
			keep := db.Tasks[i]
			in.ID, in.SpaceID, in.Created = keep.ID, keep.SpaceID, keep.Created
			if strings.TrimSpace(in.Title) == "" {
				in.Title = keep.Title
			}
			if in.Assignee == "" {
				in.Assignee = keep.Assignee
			}
			db.Tasks[i] = in
			saveDB()
			writeJSON(w, 200, in)
			return
		}
	}
	writeErr(w, 404, "Tarefa não encontrada.")
}
func handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Tasks {
		if db.Tasks[i].ID == r.PathValue("id") && db.Tasks[i].SpaceID == u.SpaceID {
			db.Tasks = append(db.Tasks[:i], db.Tasks[i+1:]...)
			saveDB()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	writeErr(w, 404, "Tarefa não encontrada.")
}

func handleCreateShop(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in ShopItem
	decode(r, &in)
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeErr(w, 400, "Escreva o que precisa comprar.")
		return
	}
	if in.Category == "" {
		in.Category = "Outros"
	}
	if in.Qty == "" {
		in.Qty = "1"
	}
	if in.Price < 0 {
		in.Price = 0
	}
	mu.Lock()
	defer mu.Unlock()
	in.ID = randHex(8)
	in.SpaceID = u.SpaceID
	in.Created = time.Now().Unix()
	db.Shopping = append(db.Shopping, in)
	saveDB()
	writeJSON(w, 201, in)
}
func handleUpdateShop(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	var in ShopItem
	decode(r, &in)
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Shopping {
		if db.Shopping[i].ID == r.PathValue("id") && db.Shopping[i].SpaceID == u.SpaceID {
			keep := db.Shopping[i]
			in.ID, in.SpaceID, in.Created = keep.ID, keep.SpaceID, keep.Created
			if strings.TrimSpace(in.Name) == "" {
				in.Name = keep.Name
			}
			if in.Category == "" {
				in.Category = keep.Category
			}
			if in.Qty == "" {
				in.Qty = keep.Qty
			}
			if in.Price < 0 {
				in.Price = 0
			}
			db.Shopping[i] = in
			saveDB()
			writeJSON(w, 200, in)
			return
		}
	}
	writeErr(w, 404, "Item não encontrado.")
}
func handleDeleteShop(w http.ResponseWriter, r *http.Request) {
	u := requireUser(w, r)
	if u == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range db.Shopping {
		if db.Shopping[i].ID == r.PathValue("id") && db.Shopping[i].SpaceID == u.SpaceID {
			db.Shopping = append(db.Shopping[:i], db.Shopping[i+1:]...)
			saveDB()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	writeErr(w, 404, "Item não encontrado.")
}

func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(base, "Programs", "RotinaDoCasal")
}
func installedExe() string {
	return filepath.Join(installDir(), "RotinaDoCasal.exe")
}
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
func makeShortcut(linkPath, target string) {
	os.MkdirAll(filepath.Dir(linkPath), 0755)
	script := "$s=(New-Object -ComObject WScript.Shell).CreateShortcut(" +
		psQuote(linkPath) + ");$s.TargetPath=" + psQuote(target) +
		";$s.WorkingDirectory=" + psQuote(filepath.Dir(target)) +
		";$s.Description='Rotina do casal';$s.Save()"
	exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass",
		"-Command", script).Run()
}
func shortcutPaths() []string {
	home, _ := os.UserHomeDir()
	paths := []string{filepath.Join(home, "Desktop", "Rotina do casal.lnk")}
	if appData := os.Getenv("APPDATA"); appData != "" {
		paths = append(paths, filepath.Join(appData, "Microsoft", "Windows",
			"Start Menu", "Programs", "Rotina do casal.lnk"))
	}
	return paths
}
func registerUninstaller(exe string) {
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\RotinaDoCasal`
	add := func(name, value string) {
		exec.Command("reg", "add", key, "/v", name, "/t", "REG_SZ",
			"/d", value, "/f").Run()
	}
	add("DisplayName", "Rotina do casal")
	add("DisplayVersion", appVersion)
	add("Publisher", "Rotina do casal")
	add("InstallLocation", installDir())
	add("DisplayIcon", exe)
	add("UninstallString", `"`+exe+`" --uninstall`)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// backupDataBeforeUpdate guarda uma cópia dos dados antes de uma
// atualização por cima. Os dados em si nunca são apagados nem
// substituídos pela instalação: eles vivem na pasta de dados do
// usuário, separada da pasta do programa.
func backupDataBeforeUpdate() {
	src := filepath.Join(dataDir(), "dados.json")
	if _, err := os.Stat(src); err != nil {
		return
	}
	dst := filepath.Join(dataDir(), "dados-backup-antes-da-atualizacao.json")
	copyFile(src, dst)
}

// stopInstalledApp fecha a cópia instalada que estiver aberta, para a
// atualização conseguir substituí-la. Só fecha o processo cujo caminho
// é exatamente o do programa instalado (nunca este instalador).
func stopInstalledApp(dest string) {
	script := "Get-Process -ErrorAction SilentlyContinue | " +
		"Where-Object { $_.Path -eq " + psQuote(dest) + " } | " +
		"Stop-Process -Force -ErrorAction SilentlyContinue"
	exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass",
		"-Command", script).Run()
	time.Sleep(500 * time.Millisecond)
}

// installAndLaunch copia o programa para o PC, cria atalhos e abre a
// cópia instalada. Se já houver uma versão instalada, ela é
// substituída por esta (atualização por cima), preservando os dados.
// Retorna true se este processo deve encerrar.
func installAndLaunch() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	for _, a := range os.Args[1:] {
		if a == "--app" {
			return false
		}
	}
	self, err := os.Executable()
	if err != nil {
		return false
	}
	dest := installedExe()
	if strings.EqualFold(filepath.Clean(self), filepath.Clean(dest)) {
		return false
	}
	os.MkdirAll(installDir(), 0755)
	if _, err := os.Stat(dest); err == nil {
		// Atualização por cima de uma versão anterior.
		backupDataBeforeUpdate()
		stopInstalledApp(dest)
	}
	if err := copyFile(self, dest); err != nil {
		// Se ainda estiver travado, renomeia o antigo (o Windows
		// permite renomear programa aberto) e tenta de novo.
		old := dest + ".antigo-" + fmt.Sprint(time.Now().Unix())
		if os.Rename(dest, old) != nil || copyFile(self, dest) != nil {
			if _, statErr := os.Stat(dest); statErr != nil {
				return false
			}
		}
	}
	// Limpa restos de atualizações anteriores.
	if olds, _ := filepath.Glob(dest + ".antigo-*"); olds != nil {
		for _, o := range olds {
			os.Remove(o)
		}
	}
	for _, link := range shortcutPaths() {
		makeShortcut(link, dest)
	}
	registerUninstaller(dest)
	exec.Command(dest, "--app", "--instalado").Start()
	return true
}
func uninstall() {
	if runtime.GOOS != "windows" {
		return
	}
	script := "Add-Type -AssemblyName System.Windows.Forms;" +
		"$r=[System.Windows.Forms.MessageBox]::Show(" +
		"'Desinstalar o Rotina do casal deste PC? Seus dados salvos serão mantidos.'," +
		"'Rotina do casal','YesNo','Question');" +
		"if($r -eq 'Yes'){exit 0}else{exit 1}"
	if exec.Command("powershell", "-NoProfile", "-ExecutionPolicy",
		"Bypass", "-Command", script).Run() != nil {
		return
	}
	for _, link := range shortcutPaths() {
		os.Remove(link)
	}
	exec.Command("reg", "delete",
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\RotinaDoCasal`,
		"/f").Run()
	self, _ := os.Executable()
	cmd := fmt.Sprintf("timeout /t 2 /nobreak >nul & del /f /q \"%s\" & rmdir \"%s\"",
		self, installDir())
	exec.Command("cmd", "/c", cmd).Start()
}

// buildMux monta as rotas internas do programa. No Windows elas são
// chamadas direto pela janela do aplicativo (ver window_windows.go),
// sem site, sem endereço e sem abrir navegador nenhum.
func buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/version", handleVersion)
	mux.HandleFunc("POST /api/update/check", handleUpdateCheck)
	mux.HandleFunc("POST /api/update/install", handleUpdateInstall)
	mux.HandleFunc("GET /api/update/config", handleUpdateConfigGet)
	mux.HandleFunc("POST /api/update/config", handleUpdateConfigSet)
	mux.HandleFunc("POST /api/register", handleRegister)
	mux.HandleFunc("POST /api/login", handleLogin)
	mux.HandleFunc("POST /api/logout", handleLogout)
	mux.HandleFunc("GET /api/me", handleMe)
	mux.HandleFunc("POST /api/profile", handleProfile)
	mux.HandleFunc("POST /api/invite/new", handleNewInvite)
	mux.HandleFunc("GET /api/state", handleState)
	mux.HandleFunc("POST /api/plans", handleCreatePlan)
	mux.HandleFunc("PUT /api/plans/{id}", handleUpdatePlan)
	mux.HandleFunc("DELETE /api/plans/{id}", handleDeletePlan)
	mux.HandleFunc("POST /api/tasks", handleCreateTask)
	mux.HandleFunc("PUT /api/tasks/{id}", handleUpdateTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", handleDeleteTask)
	mux.HandleFunc("POST /api/shopping", handleCreateShop)
	mux.HandleFunc("PUT /api/shopping/{id}", handleUpdateShop)
	mux.HandleFunc("DELETE /api/shopping/{id}", handleDeleteShop)
	return mux
}

var appMux = buildMux()

// dispatchAPI executa uma chamada da tela dentro do próprio programa
// e devolve um envelope JSON {"status":..., "data":...}. É a ponte
// entre a janela do aplicativo e as contas/planos/tarefas/compras:
// nada passa pela rede nem por um navegador.
func dispatchAPI(method, path, body string) string {
	dispatchMu.Lock()
	defer dispatchMu.Unlock()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if currentToken != "" {
		req.AddCookie(&http.Cookie{Name: "rotina_session", Value: currentToken})
	}
	rec := httptest.NewRecorder()
	appMux.ServeHTTP(rec, req)
	var data json.RawMessage
	if rec.Body.Len() > 0 {
		data = json.RawMessage(rec.Body.Bytes())
	} else {
		data = json.RawMessage("{}")
	}
	out, _ := json.Marshal(map[string]interface{}{
		"status": rec.Code,
		"data":   data,
	})
	return string(out)
}

func appHTML(installed bool) string {
	html := string(indexHTML)
	if installed {
		html = strings.Replace(html, "</body>",
			"<script>window.__INSTALADO__=true</script></body>", 1)
	}
	return html
}

func main() {
	for _, a := range os.Args[1:] {
		if a == "--uninstall" {
			uninstall()
			return
		}
	}
	if installAndLaunch() {
		return
	}
	loadDB()
	installed := false
	for _, a := range os.Args[1:] {
		if a == "--instalado" {
			installed = true
		}
	}
	runAppWindow(installed)
}
