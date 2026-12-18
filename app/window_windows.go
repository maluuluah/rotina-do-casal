//go:build windows

package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
)

// Instalador oficial do componente de janela do Windows (WebView2),
// da Microsoft. Ele só é usado se o componente ainda não estiver no
// PC; no Windows 11 e no Windows 10 atualizado ele já vem instalado
// e nada disso roda. Não é um navegador: é a peça do Windows que
// desenha a janela do próprio aplicativo.
// Fonte: https://go.microsoft.com/fwlink/p/?LinkId=2124703
//
//go:embed MicrosoftEdgeWebview2Setup.exe
var webview2Setup []byte

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	user32            = syscall.NewLazyDLL("user32.dll")
	procCreateMutexW  = kernel32.NewProc("CreateMutexW")
	procFindWindowW   = user32.NewProc("FindWindowW")
	procShowWindow    = user32.NewProc("ShowWindow")
	procSetForeground = user32.NewProc("SetForegroundWindow")
	procIsIconic      = user32.NewProc("IsIconic")
	procMessageBoxW   = user32.NewProc("MessageBoxW")
)

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func messageBox(text, title string) {
	procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		0x40) // MB_ICONINFORMATION
}

// alreadyRunning garante uma janela só: abrir o programa de novo só
// traz a janela que já está aberta para a frente, como qualquer
// aplicativo instalado.
func alreadyRunning() bool {
	_, _, err := procCreateMutexW.Call(0, 0,
		uintptr(unsafe.Pointer(utf16Ptr(`Local\RotinaDoCasal.JanelaUnica`))))
	if err != syscall.Errno(183) { // ERROR_ALREADY_EXISTS
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("Rotina do casal"))))
	if hwnd != 0 {
		if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
			procShowWindow.Call(hwnd, 9) // SW_RESTORE
		}
		procSetForeground.Call(hwnd)
	}
	return true
}

// ensureWindowComponent confere se o componente de janela do Windows
// está presente e, se não estiver, instala ele em silêncio com o
// instalador oficial embutido. Retorna false se não conseguiu.
func ensureWindowComponent() bool {
	if version, err := webviewloader.GetInstalledVersion(); err == nil && version != "" {
		return true
	}
	dir := filepath.Join(dataDir(), "componente-janela")
	if os.MkdirAll(dir, 0755) != nil {
		return false
	}
	setup := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
	if os.WriteFile(setup, webview2Setup, 0755) != nil {
		return false
	}
	// Instalação silenciosa, só para este usuário, sem pedir senha
	// de administrador.
	exec.Command(setup, "/silent", "/install").Run()
	version, err := webviewloader.GetInstalledVersion()
	return err == nil && version != ""
}

// runAppWindow abre o Rotina do casal na janela própria do programa
// instalado: título e ícone dele, presença na barra de tarefas, sem
// barra de endereço e sem abrir Chrome, Edge ou qualquer navegador.
// A tela conversa com as contas e os dados por uma ponte interna
// (dispatchAPI), sem site e sem rede.
func runAppWindow(installed bool) {
	if alreadyRunning() {
		return
	}
	if !ensureWindowComponent() {
		messageBox("Não consegui preparar a janela do programa neste PC.\n\n"+
			"Confira sua internet e abra o Rotina do casal de novo. "+
			"Se continuar assim, atualize o Windows e tente outra vez.\n\n"+
			"Suas contas e seus dados continuam salvos neste computador.",
			"Rotina do casal")
		return
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  filepath.Join(dataDir(), "janela"),
		WindowOptions: webview2.WindowOptions{
			Title:  "Rotina do casal",
			Width:  1120,
			Height: 800,
			// 32512 é o grupo de ícone do programa no executável
			// (o mesmo do atalho e da barra de tarefas).
			IconId: 32512,
			Center: true,
		},
	})
	if w == nil {
		messageBox("Não consegui abrir a janela do programa neste PC.\n\n"+
			"Feche e abra o Rotina do casal de novo. "+
			"Suas contas e seus dados continuam salvos neste computador.",
			"Rotina do casal")
		return
	}
	defer w.Destroy()
	w.SetSize(880, 620, webview2.HintMin)
	// Ponte tela -> programa. Roda fora da linha da janela para a
	// tela nunca travar (por exemplo, ao baixar uma atualização) e
	// devolve o resultado para a promessa certa na tela.
	w.Bind("rotinaApi", func(id int, method, path, body string) string {
		go func() {
			result := dispatchAPI(method, path, body)
			quoted, _ := json.Marshal(result)
			w.Dispatch(func() {
				w.Eval("window.__rotinaResolve(" +
					jsonNumber(id) + "," + string(quoted) + ")")
			})
		}()
		return ""
	})
	w.SetHtml(appHTML(installed))
	w.Run()
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
