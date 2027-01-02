// Command crown-library opens Simple with a private profile library.
package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	"ThroneCore/crown/desktop"
	"ThroneCore/crown/desktop/shortcuts"
)

func init() {
	if runtime.GOOS == "darwin" {
		runtime.LockOSThread()
	}
}

func main() { shortcuts.RunMain(run) }

func run() {
	vm := os.Getenv("CROWN_LIBRARY_TEST_VM") == "1"
	headless := os.Getenv("THRONE_HEADLESS")
	status, code, handled := dispatchQtCopy(context.Background(), os.Args[1:], vm, headless, desktop.RunLibraryWithQtCopy)
	if handled {
		if code != 0 {
			fmt.Fprintln(os.Stderr, status)
			os.Exit(code)
		}
		return
	}
	args, err := prepareLaunch(os.Args[1:], headless, waitQtOwner)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if err == errQtOwner {
			os.Exit(1)
		}
		os.Exit(2)
	}
	if len(args) == 1 && args[0] == "--restore-library-proxy" {
		if desktop.WatchLibraryProxy() != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "--quit-owner" {
		if len(args) != 2 {
			os.Exit(2)
		}
		if desktop.QuitLibraryOwner(args[1], vm) != nil {
			os.Exit(1)
		}
		return
	}
	// Only a genuinely empty command line can enter the standalone VM wizard.
	if show, err := desktop.ShouldShowQtWizard(os.Args[1:]); err != nil || show {
		if err != nil || desktop.RunQtWizard(context.Background()) != nil {
			fmt.Fprintln(os.Stderr, "Crown Simple could not complete the profile transition.")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "--qt-") {
		status, code := transition(context.Background(), vm, args, desktop.RunQtTransition)
		if code != 0 {
			fmt.Fprintln(os.Stderr, status)
			os.Exit(code)
		}
		fmt.Println(status)
		return
	}
	if len(args) > 1 {
		os.Exit(2)
	}
	action := "SHOW"
	if len(args) == 1 {
		switch args[0] {
		case "--version":
			fmt.Println("Crown Simple · experimental profile library")
			return
		case "-h", "--help", "--help-all":
			fmt.Println("Crown [-tray | -quit | crown://addsub?url=…]")
			fmt.Println("Тестовая версия Simple с отдельными профилями. Локальный прокси 127.0.0.1, порт 2080–2095. Системный прокси включается в настройках.")
			if vm {
				fmt.Println("Режим стенда. Подписки и проверка соединения только через локальный стенд в ВМ.")
				fmt.Println("Для искусственного профиля в CrownSimplePreviewVM-transition запуск без параметров откроет мастер перехода.")
				fmt.Println("Crown --qt-check | --qt-select <текущий ID> <новый ID> | --qt-return <имя.thrn>")
			} else {
				fmt.Println("Crown --qt-copy <абсолютный путь к папке config> — скопировать профиль Qt при первом запуске с вашего согласия.")
				fmt.Println("Подписки по HTTPS. Проверка при подключении через https://www.gstatic.com/generate_204.")
				fmt.Println("CROWN_LIBRARY_CHECK_PATH=1 включает повторные проверки того же адреса при отсутствии входящего трафика.")
			}
			fmt.Println(desktop.MigrationHelp)
			return
		case "-quit":
			action = "QUIT"
		case "-tray":
			action = "TRAY"
		default:
			action = args[0]
		}
	}
	var bindings map[string]string
	if vm {
		bindings = map[string]string{
			"hk_mw":        os.Getenv("CROWN_STAND_SHOW_KEY"),
			"hk_startstop": os.Getenv("CROWN_STAND_TOGGLE_KEY"),
		}
	}
	err = desktop.RunLibrary(context.Background(), action, vm, bindings)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Crown Simple could not open or activate the desktop.")
		os.Exit(1)
	}
}
