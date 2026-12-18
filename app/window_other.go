//go:build !windows

package main

import (
	"fmt"
	"net/http"
	"os"
)

// Fora do Windows não existe a janela do aplicativo; este caminho
// existe só para desenvolvimento e testes automatizados da lógica
// (contas, convite, planos, tarefas, compras e atualização). O
// programa entregue para a usuária é o do Windows, que abre na
// janela própria em window_windows.go, sem navegador.
func runAppWindow(installed bool) {
	port := os.Getenv("ROTINA_PORT")
	if port == "" {
		port = "47831"
	}
	fmt.Println("Rotina do casal (modo de teste) em http://127.0.0.1:" + port + "/")
	http.ListenAndServe("127.0.0.1:"+port, appMux)
}
