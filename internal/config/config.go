package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/go-jsonnet"
	"github.com/google/go-jsonnet/ast"
)

// Config is a parsed Jsonnet config. It is safe for concurrent use.
type Config struct {
	path     string
	source   string
	files    importer
	runtimes sync.Pool // *runtime, as a [jsonnet.VM] is not safe for concurrent use
}

// Load reads and parses the config file.
func Load(path string) (*Config, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		// don't need to include "path" in error, as [os.ReadFile] already does that
		return nil, fmt.Errorf("load config file: %w", err)
	}
	return Parse(path, source)
}

// Parse parses the Jsonnet file content. The path is shown in errors,
// and relative imports are resolved from its directory.
//
// All imported files are read here, and never again, so that later changes
// to them on disk don't affect this config.
func Parse(path string, source []byte) (*Config, error) {
	c := &Config{path: path, source: string(source)}
	files, err := readImports(c.path, c.source)
	if err != nil {
		return nil, err
	}
	c.files = files
	rt, err := c.newRuntime()
	if err != nil {
		return nil, err
	}
	c.runtimes.Put(rt)
	return c, nil
}

// Evaluate calls the config function with the claims as its "claims" argument.
// It returns the entries of the returned list as compact JSON, without the null entries.
// The backend defines what the entries must look like.
func (c *Config) Evaluate(claims map[string]any) ([]json.RawMessage, error) {
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return nil, fmt.Errorf("encode claims: %w", err)
	}
	output, err := c.evaluate(string(claimsJSON))
	if err != nil {
		return nil, err
	}
	var entries []json.RawMessage
	if err := json.Unmarshal([]byte(output), &entries); err != nil {
		return nil, fmt.Errorf("config must return a list: %w", err)
	}
	result := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		var compact bytes.Buffer
		if err := json.Compact(&compact, entry); err != nil {
			return nil, err
		}
		// from "if cond then entry" without an else
		if compact.String() == "null" {
			continue
		}
		result = append(result, compact.Bytes())
	}
	return result, nil
}

func (c *Config) evaluate(claimsJSON string) (string, error) {
	rt, ok := c.runtimes.Get().(*runtime)
	if !ok {
		var err error
		if rt, err = c.newRuntime(); err != nil {
			return "", err
		}
	}
	defer c.runtimes.Put(rt)
	// a top-level argument, unlike an ext var, keeps the VM's cache of evaluated imports
	rt.vm.TLACode("claims", claimsJSON)
	return rt.vm.Evaluate(rt.node)
}

// runtime is a VM together with its own parsed copy of the config.
// The VM caches evaluated imports, so they are only evaluated once per runtime.
type runtime struct {
	vm   *jsonnet.VM
	node ast.Node
}

func (c *Config) newRuntime() (*runtime, error) {
	node, err := jsonnet.SnippetToAST(c.path, c.source)
	if err != nil {
		return nil, err
	}
	vm := jsonnet.MakeVM()
	vm.Importer(c.files)
	return &runtime{vm: vm, node: node}, nil
}

// readImports reads the config and all files it imports, directly or indirectly.
func readImports(path, source string) (importer, error) {
	files := importer{resolveImport("", path): jsonnet.MakeContents(source)}
	vm := jsonnet.MakeVM()
	vm.Importer(fileReader{files})
	if _, err := vm.FindDependencies("", []string{path}); err != nil {
		return nil, err
	}
	return files, nil
}

// importer serves the files read by [readImports], keyed by [resolveImport].
// It is never changed after [Parse], so all runtimes of a [Config] can share it
// without locking, and they all see the same content even if the files change on disk.
type importer map[string]jsonnet.Contents

func (files importer) Import(importedFrom, importedPath string) (jsonnet.Contents, string, error) {
	path := resolveImport(importedFrom, importedPath)
	contents, ok := files[path]
	if !ok {
		return jsonnet.Contents{}, "", fmt.Errorf("import %q was not read at startup", importedPath)
	}
	return contents, path, nil
}

// fileReader reads files from disk into an [importer]. Only used by [readImports].
type fileReader struct {
	files importer
}

func (r fileReader) Import(importedFrom, importedPath string) (jsonnet.Contents, string, error) {
	path := resolveImport(importedFrom, importedPath)
	if contents, ok := r.files[path]; ok {
		return contents, path, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return jsonnet.Contents{}, "", fmt.Errorf("couldn't open import %q: %w", importedPath, err)
	}
	contents := jsonnet.MakeContentsRaw(b)
	r.files[path] = contents
	return contents, path, nil
}

// resolveImport returns the path of an imported file, relative to the importing file.
func resolveImport(importedFrom, importedPath string) string {
	if filepath.IsAbs(importedPath) {
		return filepath.Clean(importedPath)
	}
	dir, _ := filepath.Split(importedFrom)
	return filepath.Join(dir, importedPath)
}
