package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"relay.local/relay/services/statichost"
)

type projectPackage struct {
	PackageManager  string
	Scripts         map[string]string
	Dependencies    map[string]string
	DevDependencies map[string]string
}

func (p projectPackage) depends(name string) bool {
	return p.Dependencies[name] != "" || p.DevDependencies[name] != ""
}

func readProject(dir string) (string, projectPackage, []byte, error) {
	var info projectPackage
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", info, nil, err
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return absolute, info, nil, err
	}
	defer root.Close()
	data, err := readProjectFile(root, "package.json")
	if err == nil {
		err = json.Unmarshal(data, &info)
	}
	return absolute, info, data, err
}

func readProjectFile(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	const limit = 256 << 10
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid project metadata")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return nil, errors.New("project metadata is too large")
	}
	return data, err
}

func packageManager(dir, declared string) (string, error) {
	manager := strings.SplitN(declared, "@", 2)[0]
	if manager == "" {
		locks := []struct{ file, manager string }{
			{"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"},
			{"bun.lock", "bun"}, {"bun.lockb", "bun"},
		}
		for _, lock := range locks {
			if _, err := os.Lstat(filepath.Join(dir, lock.file)); err == nil {
				if manager != "" && manager != lock.manager {
					return "", errors.New("multiple package managers detected; specify packageManager in package.json")
				}
				manager = lock.manager
			}
		}
		if manager == "" {
			manager = "npm"
		}
	}
	switch manager {
	case "npm", "pnpm", "yarn", "bun":
		return manager, nil
	default:
		return "", errors.New("unsupported package manager")
	}
}

type compatibilityPlan struct {
	Directory string `json:"directory"`
	Output    string `json:"output,omitempty"`
	Expected  string `json:"expected,omitempty"`
	Framework string `json:"framework"`
	Manager   string `json:"manager,omitempty"`
	Script    string `json:"script,omitempty"`
	Command   string `json:"command,omitempty"`
	Digest    string `json:"digest,omitempty"`
	Mode      string `json:"mode"`
	Package   bool   `json:"package"`
}

func inspectProject(ctx context.Context, dir string) (compatibilityPlan, error) {
	absolute, pkg, data, err := readProject(dir)
	hasPackage := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return compatibilityPlan{}, err
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return compatibilityPlan{}, err
	}
	defer root.Close()

	plan := compatibilityPlan{Directory: absolute, Framework: "html", Mode: "static", Package: hasPackage}
	candidates := []string{"out", "dist", "build", ".output/public"}
	if !hasPackage {
		candidates = append([]string{"."}, candidates...)
	}
	if hasPackage {
		plan.Framework, plan.Expected, plan.Mode = "javascript", "dist", "unknown"
		plan.Script = "build"
		switch {
		case pkg.depends("next"):
			plan.Framework, plan.Expected, plan.Mode = "next", "out", "static"
		case pkg.depends("nuxt"):
			plan.Framework, plan.Expected, plan.Mode = "nuxt", ".output/public", "server"
			plan.Script = "generate"
			if pkg.Scripts[plan.Script] != "" {
				plan.Mode = "static"
			}
		case pkg.depends("@sveltejs/kit"):
			plan.Framework, plan.Expected, plan.Mode = "sveltekit", "build", "server"
			if pkg.depends("@sveltejs/adapter-static") {
				plan.Mode = "static"
			}
		case pkg.depends("astro"):
			plan.Framework = "astro"
			// A ready output is checked below. A source project might use SSR.
		case pkg.depends("vite"):
			plan.Framework, plan.Mode = "vite", "static"
		case pkg.depends("react-scripts"):
			plan.Framework, plan.Expected, plan.Mode = "react", "build", "static"
		case pkg.depends("@vue/cli-service"):
			plan.Framework, plan.Mode = "vue", "static"
		case pkg.depends("react"):
			plan.Framework = "react"
		case pkg.depends("vue"):
			plan.Framework = "vue"
		}
		candidates = append([]string{plan.Expected}, candidates...)
		plan.Manager, _ = packageManager(absolute, pkg.PackageManager)
		plan.Command = pkg.Scripts[plan.Script]
		if plan.Mode == "server" || plan.Manager == "" || plan.Command == "" {
			plan.Script, plan.Command = "", ""
		} else {
			hash := sha256.New()
			_, _ = hash.Write(data)
			_, _ = io.WriteString(hash, "\x00"+absolute+"\x00"+plan.Manager+"\x00"+plan.Script)
			if plan.Framework == "next" {
				for _, name := range nextConfigNames {
					if config, err := readProjectFile(root, name); err == nil {
						_, _ = io.WriteString(hash, "\x00"+name+"\x00")
						_, _ = hash.Write(config)
					}
				}
			}
			plan.Digest = hex.EncodeToString(hash.Sum(nil))
		}
	}
	// A Next.js source selection always builds the current files. A ready export
	// can still be selected directly by choosing its output directory.
	if plan.Framework == "next" && plan.Digest != "" {
		return plan, nil
	}
	for _, candidate := range candidates {
		relCandidate := filepath.FromSlash(candidate)
		info, err := root.Lstat(filepath.Join(relCandidate, "index.html"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		output := filepath.Join(absolute, relCandidate)
		if err := statichost.Pack(ctx, output, io.Discard); err != nil {
			return compatibilityPlan{}, err
		}
		plan.Output, plan.Mode = output, "static"
		return plan, nil
	}
	if !hasPackage {
		return compatibilityPlan{}, &statichost.AssetError{
			Code: "missing_index", Path: "index.html", Stage: "file_validation", Action: "choose_output",
		}
	}
	return plan, nil
}

var errBuildPlanChanged = errors.New("previewChanged")

func buildStatic(ctx context.Context, dir, digest string) (output string, cleanup func(), err error) {
	noCleanup := func() {}
	plan, err := inspectProject(ctx, dir)
	if err != nil {
		return "", noCleanup, err
	}
	if plan.Digest == "" || plan.Digest != digest || plan.Output != "" {
		return "", noCleanup, errBuildPlanChanged
	}
	manager, err := exec.LookPath(plan.Manager)
	if err != nil {
		return "", noCleanup, errBuildTool
	}
	build, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if plan.Framework == "next" {
		output, cleanup, err := buildNextExport(build, plan, manager)
		if !errors.Is(err, errNextSecurity) {
			return output, cleanup, err
		}
		// The attempted build failed. Only the original, complete export is eligible.
		root, readyErr := openNextPreviewExport(plan.Directory)
		if readyErr != nil {
			return "", noCleanup, err
		}
		_ = root.Close()
		output = filepath.Join(plan.Directory, "out")
		if err := statichost.Pack(build, output, io.Discard); err != nil {
			return "", noCleanup, err
		}
		return output, noCleanup, nil
	}
	if err := previewProcess(build, io.Discard, plan.Directory, manager, "run", plan.Script); err != nil {
		return "", noCleanup, errStaticBuild
	}
	result, err := inspectProject(build, dir)
	if err == nil && result.Output == "" {
		err = errStaticBuild
	}
	return result.Output, noCleanup, err
}
