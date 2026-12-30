package main

import (
	"fmt"
	"os"
)

const version = "0.2.0"

func main() {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "version", "--version", "-v":
			fmt.Println("blamewindow", version)
			return
		case "--help", "-h":
			fmt.Println("BlameWindow — 给 Windows 窗口加彩色边框与警示条")
			fmt.Println("用法: blamewindow [--version]")
			return
		}
	}
	runGUI()
}
