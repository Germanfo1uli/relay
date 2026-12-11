package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type previewPlan struct {
	Directory   string `json:"directory"`
	Manager     string `json:"manager"`
	Framework   string `json:"framework"`
	BuildScript string `json:"buildScript"`
	StartScript string `json:"startScript,omitempty"`
	Digest      string `json:"digest"`
}

func planPreview(dir string) (previewPlan, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return previewPlan{}, err
	}
	pkg, err := os.Open(filepath.Join(absolute, "package.json"))
	if err != nil {
		return previewPlan{}, err
	}
	defer pkg.Close()
	data, err := io.ReadAll(io.LimitReader(pkg, 256<<10))
	if err != nil {
		return previewPlan{}, err
	}
	var info struct {
		PackageManager  string
		Scripts         map[string]string
		Dependencies    map[string]string
		DevDependencies map[string]string
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return previewPlan{}, errors.New("invalid or oversized package.json")
	}
	if info.Scripts["build"] == "" {
		return previewPlan{}, errors.New("package.json has no build script")
	}
	plan := previewPlan{Directory: absolute, BuildScript: info.Scripts["build"], StartScript: info.Scripts["start"]}
	for _, framework := range []string{"next", "vite"} {
		if info.Dependencies[framework] != "" || info.DevDependencies[framework] != "" {
			plan.Framework = framework
			break
		}
	}
	switch plan.Framework {
	case "next":
		if info.Scripts["start"] == "" {
			return previewPlan{}, errors.New("Next.js preview needs a production start script")
		}
	case "vite":
		if info.Dependencies["@sveltejs/kit"] != "" || info.DevDependencies["@sveltejs/kit"] != "" ||
			info.Dependencies["nuxt"] != "" || info.DevDependencies["nuxt"] != "" ||
			info.Dependencies["astro"] != "" || info.DevDependencies["astro"] != "" {
			return previewPlan{}, errors.New("use Live Hosting for this framework; its Vite output may need a server adapter")
		}
	default:
		return previewPlan{}, errors.New("Optimized Preview currently supports Next.js and static Vite")
	}
	if info.PackageManager != "" {
		plan.Manager = strings.SplitN(info.PackageManager, "@", 2)[0]
	} else {
		locks := []struct{ file, manager string }{
			{"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"},
		}
		for _, lock := range locks {
			if _, err := os.Stat(filepath.Join(absolute, lock.file)); err == nil {
				if plan.Manager != "" && plan.Manager != lock.manager {
					return previewPlan{}, errors.New("multiple package managers detected; specify packageManager in package.json")
				}
				plan.Manager = lock.manager
			}
		}
		if plan.Manager == "" {
			plan.Manager = "npm"
		}
	}
	switch plan.Manager {
	case "npm", "pnpm", "yarn", "bun":
	default:
		return previewPlan{}, errors.New("unsupported package manager")
	}
	plan.Digest = fmt.Sprintf("%x", sha256.Sum256(append(data, []byte("\x00"+plan.Manager+"\x00"+absolute)...)))
	return plan, nil
}

func previewCLI(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("preview", flag.ContinueOnError)
	dir := flags.String("dir", "", "Next.js or Vite project directory")
	allow := flags.Bool("allow-scripts", false, "authorize the displayed project commands")
	port := flags.Int("port", 0, "preview port; choose a free port by default")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("use relay preview --dir PROJECT")
	}
	plan, err := planPreview(*dir)
	if err != nil {
		return err
	}
	fmt.Printf("Working directory: %s\nBuild: %s run build\n", plan.Directory, plan.Manager)
	if plan.Framework == "next" {
		fmt.Printf("Serve: %s run start (127.0.0.1, separate port)\n", plan.Manager)
	} else {
		fmt.Println("Serve: dist/ via Relay on 127.0.0.1")
	}
	if !*allow {
		return nil
	}
	return runPreview(ctx, plan, *port, os.Stdout, func(phase string, port int) {
		if phase == "ready" {
			fmt.Printf("Listening on http://127.0.0.1:%d — use Local Sites to publish\n", port)
		}
	})
}

func runPreview(ctx context.Context, plan previewPlan, port int, logs io.Writer, report func(string, int)) error {
	if _, err := os.Stat(filepath.Join(plan.Directory, "node_modules")); err != nil {
		if _, pnpErr := os.Stat(filepath.Join(plan.Directory, ".pnp.cjs")); pnpErr != nil {
			return errors.New("project dependencies are missing; install them with the selected package manager")
		}
	}
	if port != 0 && (port < 1024 || port > 65535) {
		return errors.New("preview port must be 0 or between 1024 and 65535")
	}
	manager, err := exec.LookPath(plan.Manager)
	if err != nil {
		return fmt.Errorf("%s is unavailable in PATH", plan.Manager)
	}
	report("building", 0)
	build, stopBuild := context.WithTimeout(ctx, 15*time.Minute)
	defer stopBuild()
	if err := previewProcess(build, logs, plan.Directory, manager, "run", "build"); err != nil {
		return fmt.Errorf("build failed: %w", err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	address := listener.Addr().String()
	if plan.Framework == "next" {
		listener.Close()
		_, chosen, _ := net.SplitHostPort(address)
		start := []string{"run", "start"}
		if plan.Manager == "npm" {
			start = append(start, "--")
		}
		start = append(start, "--hostname", "127.0.0.1", "--port", chosen)
		ready, stopReady := context.WithCancel(ctx)
		defer stopReady()
		report("starting", 0)
		go waitPreview(ready, address, report)
		return previewProcess(ctx, logs, plan.Directory, manager, start...)
	}
	root, err := os.OpenRoot(filepath.Join(plan.Directory, "dist"))
	if err != nil {
		return errors.New("the Vite build did not produce dist/")
	}
	defer root.Close()
	if index, err := root.Stat("index.html"); err != nil || !index.Mode().IsRegular() {
		return errors.New("dist/ must contain a static index.html")
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		for _, component := range strings.Split(name, "/") {
			if strings.HasPrefix(component, ".") || component == "node_modules" {
				http.NotFound(w, r)
				return
			}
		}
		info, err := root.Stat(name)
		if err != nil && filepath.Ext(name) == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
			name = "index.html"
			info, err = root.Stat(name)
		}
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFileFS(w, r, root.FS(), name)
	}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	report("ready", listener.Addr().(*net.TCPAddr).Port)
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func previewProcess(ctx context.Context, logs io.Writer, dir, executable string, args ...string) error {
	process, err := previewCommand(ctx, executable, args)
	if err != nil {
		return err
	}
	process.Dir = dir
	process.Stdout, process.Stderr = logs, logs
	process.WaitDelay = 4 * time.Second
	return runPreviewProcess(ctx, process)
}

func waitPreview(ctx context.Context, address string, report func(string, int)) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	timer := time.NewTicker(400 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
		if err != nil {
			return
		}
		resp, err := client.Do(request)
		if err == nil {
			resp.Body.Close()
			_, port, _ := net.SplitHostPort(address)
			value, _ := strconv.Atoi(port)
			report("ready", value)
			return
		}
	}
}
