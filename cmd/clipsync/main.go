package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/lucascardev/copy-and-paste-iphone/internal/clipboard"
	"github.com/lucascardev/copy-and-paste-iphone/internal/notify"
	"github.com/lucascardev/copy-and-paste-iphone/internal/qr"
	"github.com/lucascardev/copy-and-paste-iphone/internal/server"
	"github.com/lucascardev/copy-and-paste-iphone/internal/service"
	"github.com/lucascardev/copy-and-paste-iphone/internal/tailscale"
	"github.com/lucascardev/copy-and-paste-iphone/internal/wifi"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve":
			runServe(os.Args[2:])
			return
		case "install":
			runInstall(os.Args[2:])
			return
		case "uninstall":
			runUninstall()
			return
		case "status":
			runStatus(os.Args[2:])
			return
		case "offline":
			runOffline(os.Args[2:])
			return
		case "wifi":
			runWiFiQR()
			return
		case "version", "--version", "-v":
			fmt.Printf("clipsync %s (%s) %s/%s\n", version, commit, runtime.GOOS, runtime.GOARCH)
			return
		case "help", "--help", "-h":
			printHelp()
			return
		}
	}
	runServe(os.Args[1:])
}

func printHelp() {
	fmt.Printf(`ClipSync %s — Cross-platform shared clipboard & file transfer over Tailscale

Usage:
  clipsync [serve] [flags]   Run the HTTP server in the foreground
  clipsync offline [--port]  Start Offline Hotspot mode (sync & receive Wi-Fi keys with no internet)
  clipsync wifi              Show a scannable QR code for this computer's current Wi-Fi
  clipsync install [--port]  Install binary & auto-start background service + show QR code
  clipsync uninstall         Stop and remove background service & binary
  clipsync status [--port]   Check server health, Tailscale address & show QR code
  clipsync version           Print version information

Environment variables:
  CLIP_HOST            Listen address (default: 0.0.0.0)
  CLIP_PORT            Listen port (default: 8787)
  CLIP_SAVE_DIR        Directory for received files (default: ~/Downloads/iPhone)
  CLIP_ALLOW_ALL_IPS      Set to 1 to disable Tailscale/localhost IP allowlist
  CLIP_MAX_UPLOAD_MB      Maximum upload size in MiB (default: 512)
  CLIP_NO_STARTUP_NOTIFY  Set to 1 to disable startup desktop notification
`, version)
}

func defaultSaveDir() string {
	if v := os.Getenv("CLIP_SAVE_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "iPhone"
	}
	return filepath.Join(home, "Downloads", "iPhone")
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fs.String("host", envStr("CLIP_HOST", "0.0.0.0"), "Listen host")
	port := fs.Int("port", envInt("CLIP_PORT", 8787), "Listen port")
	saveDir := fs.String("save-dir", defaultSaveDir(), "Directory for received files")
	allowAll := fs.Bool("allow-all-ips", os.Getenv("CLIP_ALLOW_ALL_IPS") == "1", "Disable Tailscale/localhost IP allowlist")
	maxUploadMB := fs.Int64("max-upload-mb", int64(envInt("CLIP_MAX_UPLOAD_MB", 512)), "Max upload size in MiB")
	quiet := fs.Bool("quiet", os.Getenv("CLIP_NO_STARTUP_NOTIFY") == "1", "Disable startup desktop notification")
	_ = fs.Parse(args)

	if err := os.MkdirAll(*saveDir, 0o755); err != nil {
		log.Fatalf("Failed to create save dir %s: %v", *saveDir, err)
	}

	backend := clipboard.New()
	srv := server.New(server.Config{
		Host:         *host,
		Port:         *port,
		SaveDir:      *saveDir,
		AllowAllIPs:  *allowAll,
		AllowHotspot: true,
		MaxUploadMB:  *maxUploadMB,
		Version:      version,
		Clipboard:    backend,
	})

	addr := fmt.Sprintf("%s:%d", *host, *port)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Failed to listen on %s: %v", addr, err)
	}

	log.Printf("ClipSync %s listening on http://%s (backend: %s, save dir: %s)", version, addr, backend.Name(), *saveDir)
	if !backend.Ready() {
		log.Printf("WARNING: %s", backend.MissingHint())
	}

	if !*quiet {
		go sendStartupNotification(*port, backend)
	}
	go monitorConnectivity(*port, *quiet)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server error: %v", err)
	}
}

func sendStartupNotification(port int, backend clipboard.Backend) {
	if !backend.Ready() {
		notify.Send("ClipSync started (clipboard missing)", backend.MissingHint())
		return
	}
	ts := tailscale.Detect()
	host := ts.DNSName
	if host == "" {
		host = ts.IPv4
	}
	if host != "" {
		notify.Send("ClipSync is running", fmt.Sprintf("Ready on Tailscale: http://%s:%d/", host, port))
	} else {
		notify.Send("ClipSync is running", fmt.Sprintf("Listening on port %d (connect Tailscale to sync)", port))
	}
}

func monitorConnectivity(port int, quiet bool) {
	wasOnline := wifi.IsOnline()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		online := wifi.IsOnline()
		if wasOnline && !online {
			log.Printf("Network offline detected")
			if !quiet {
				if ip := wifi.DetectIPhoneHotspotIP(); ip != "" {
					notify.Send("Wi-Fi offline — iPhone link detected", fmt.Sprintf("Open http://%s:%d/ on iPhone to sync or share Wi-Fi keys.", ip, port))
				} else {
					notify.Send("Wi-Fi offline", "Plug in iPhone USB/Hotspot or run 'clipsync offline' to sync & share Wi-Fi keys.")
				}
			}
		} else if !wasOnline && online {
			log.Printf("Network connectivity restored")
			if !quiet {
				notify.Send("Wi-Fi restored", "ClipSync is back online on Tailscale.")
			}
		}
		wasOnline = online
	}
}

func runOffline(args []string) {
	fs := flag.NewFlagSet("offline", flag.ExitOnError)
	port := fs.Int("port", envInt("CLIP_PORT", 8787), "Listen port")
	saveDir := fs.String("save-dir", defaultSaveDir(), "Directory for received files")
	_ = fs.Parse(args)

	if err := os.MkdirAll(*saveDir, 0o755); err != nil {
		log.Fatalf("Failed to create save dir %s: %v", *saveDir, err)
	}

	fmt.Println("==================================================")
	fmt.Println("  ClipSync — Offline Mode (No Internet Needed)")
	fmt.Println("==================================================")

	hotspotStarted := false
	localIP := wifi.DetectIPhoneHotspotIP()
	if localIP != "" {
		fmt.Printf("Detected iPhone Personal Hotspot / USB link: %s\n", localIP)
	} else {
		fmt.Println("Starting temporary local Wi-Fi hotspot…")
		info, err := wifi.StartHotspot()
		if err != nil {
			log.Fatalf("Offline hotspot error: %v", err)
		}
		hotspotStarted = true
		localIP = info.IP
		defer func() {
			fmt.Println("\nStopping temporary offline hotspot…")
			_ = wifi.StopHotspot()
		}()

		wifiQR := wifi.FormatQR(info.SSID, info.Password, "WPA")
		fmt.Printf("\nStep 1 — Scan with iPhone Camera to join PC Wi-Fi:\n")
		fmt.Printf("  Wi-Fi:    %s\n  Password: %s\n", info.SSID, info.Password)
		if code, err := qr.RenderTerminal(wifiQR); err == nil {
			fmt.Print(code)
		}
	}

	appURL := fmt.Sprintf("http://%s:%d/", localIP, *port)
	fmt.Printf("\nStep 2 — Open ClipSync Companion App (works 100%% offline + Share Wi-Fi to PC):\n")
	fmt.Printf("  App URL:  %s\n", appURL)
	if code, err := qr.RenderTerminal(appURL); err == nil {
		fmt.Print(code)
	}
	fmt.Println("Press Ctrl+C to stop Offline Mode.")

	backend := clipboard.New()
	srv := server.New(server.Config{
		Host:         "0.0.0.0",
		Port:         *port,
		SaveDir:      *saveDir,
		AllowHotspot: true,
		Version:      version,
		Clipboard:    backend,
	})

	addr := fmt.Sprintf("0.0.0.0:%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if hotspotStarted {
			fmt.Printf("\nNote: Background ClipSync service is already listening on port %d — keeping hotspot active!\n", *port)
			stop := make(chan os.Signal, 1)
			signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
			<-stop
			return
		}
		log.Fatalf("Failed to listen on %s: %v", addr, err)
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()
	_ = httpSrv.Serve(ln)
}

func runWiFiQR() {
	creds, err := wifi.CurrentNetwork()
	if err != nil {
		log.Fatalf("Cannot read current Wi-Fi: %v", err)
	}
	payload := wifi.FormatQR(creds.SSID, creds.Password, creds.Security)
	fmt.Printf("Wi-Fi SSID: %s\n", creds.SSID)
	if code, err := qr.RenderTerminal(payload); err == nil {
		fmt.Print(code)
	}
}

func targetInstallPath() (string, error) {
	if runtime.GOOS == "windows" {
		localApp := os.Getenv("LOCALAPPDATA")
		if localApp == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			localApp = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(localApp, "clipsync", "clipsync.exe"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", "clipsync"), nil
}

func runInstall(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	port := fs.Int("port", envInt("CLIP_PORT", 8787), "Listen port")
	_ = fs.Parse(args)

	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("Cannot locate current executable: %v", err)
	}
	exe, _ = filepath.EvalSymlinks(exe)

	dest, err := targetInstallPath()
	if err != nil {
		log.Fatalf("Cannot determine install path: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		log.Fatalf("Failed to create %s: %v", filepath.Dir(dest), err)
	}

	if exe != dest {
		if err := copyFile(exe, dest); err != nil {
			log.Fatalf("Failed to copy binary to %s: %v", dest, err)
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(dest, 0o755)
		}
		fmt.Printf("Installed binary: %s\n", dest)
	}

	if err := service.Install(dest, *port); err != nil {
		log.Fatalf("Failed to install background service: %v", err)
	}
	fmt.Printf("Enabled background service: %s\n", service.ServiceLocation())

	// Wait briefly for the service to start
	time.Sleep(1200 * time.Millisecond)
	printStatusAndQR(*port)
}

func runUninstall() {
	if err := service.Uninstall(); err != nil {
		log.Printf("Warning removing service: %v", err)
	}
	if dest, err := targetInstallPath(); err == nil {
		_ = os.Remove(dest)
	}
	fmt.Println("ClipSync uninstalled cleanly.")
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	port := fs.Int("port", envInt("CLIP_PORT", 8787), "Listen port")
	_ = fs.Parse(args)
	printStatusAndQR(*port)
}

func printStatusAndQR(port int) {
	fmt.Println("")
	fmt.Println("=== ClipSync Status ===")
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
	if err != nil {
		fmt.Printf("Server:  NOT RUNNING on port %d (%v)\n", port, err)
	} else {
		defer resp.Body.Close()
		var data map[string]any
		if json.NewDecoder(resp.Body).Decode(&data) == nil && data["clipboard_backend"] != nil {
			fmt.Printf("Server:  RUNNING on port %d (backend: %v)\n", port, data["clipboard_backend"])
		} else {
			fmt.Printf("Server:  RUNNING on port %d\n", port)
		}
	}

	ts := tailscale.Detect()
	host := ts.DNSName
	if host == "" {
		host = ts.IPv4
	}

	if host != "" {
		appURL := fmt.Sprintf("http://%s:%d/", host, port)
		clipURL := fmt.Sprintf("http://%s:%d/clip", host, port)
		fmt.Printf("App URL: %s\n", appURL)
		fmt.Printf("API URL: %s\n", clipURL)
		if ts.DNSName != "" && ts.IPv4 != "" {
			fmt.Printf("IPv4:    http://%s:%d/\n", ts.IPv4, port)
		}
		fmt.Println("\nScan with your iPhone camera (with Tailscale ON) → Share → Add to Home Screen:")
		if code, err := qr.RenderTerminal(appURL); err == nil {
			fmt.Print(code)
		}
	} else if ts.Installed {
		fmt.Println("Tailscale: installed, but not connected yet. Run: sudo tailscale up")
	} else {
		fmt.Println("Tailscale: not installed. Get it at https://tailscale.com/download")
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
