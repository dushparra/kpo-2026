package buildcheck

import (
	"archive/zip"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"path"
	"strings"
)

const (
	maxEntries     = 512
	maxExpanded    = 32 << 20
	maxSourceBytes = 1 << 20
)

type Finding struct {
	Name   string
	Passed bool
	Detail string
}

// Check проверяет структуру проекта, синтаксис Go и наличие точки входа без запуска компилятора.
func Check(filename string, data []byte) []Finding {
	if len(data) == 0 {
		return []Finding{{Name: "artifact", Detail: "Файл пуст"}}
	}
	checks := []Finding{{Name: "artifact", Passed: true, Detail: "Файл содержит данные"}}
	switch strings.ToLower(path.Ext(filename)) {
	case ".go":
		entrypoint, err := inspectSource(filename, data)
		if err != nil {
			return append(checks, Finding{Name: "go_source", Detail: err.Error()})
		}
		checks = append(checks, Finding{Name: "go_source", Passed: true, Detail: "Синтаксис Go корректен"})
		return append(checks, entrypointCheck(entrypoint))
	case ".zip":
		return append(checks, inspectArchive(data)...)
	default:
		return append(checks, Finding{Name: "format", Detail: "Поддерживаются файл .go и ZIP-архив Go-проекта"})
	}
}

func inspectArchive(data []byte) []Finding {
	modules, sources, err := archiveSources(data)
	if err != nil {
		return []Finding{{Name: "zip", Detail: err.Error()}}
	}
	checks := []Finding{{Name: "zip", Passed: true, Detail: "Структура ZIP корректна"}}
	if len(modules) == 0 {
		return append(checks, Finding{Name: "go_module", Detail: "В архиве нет go.mod с директивой module"})
	}
	checks = append(checks, Finding{Name: "go_module", Passed: true, Detail: "Найден Go-модуль"})

	var checked int
	var entrypoint bool
	for _, source := range sources {
		if !inModule(source.Name, modules) {
			continue
		}
		data, err := readEntry(source)
		if err != nil {
			return append(checks, Finding{Name: "go_source", Detail: err.Error()})
		}
		hasMain, err := inspectSource(source.Name, data)
		if err != nil {
			return append(checks, Finding{Name: "go_source", Detail: err.Error()})
		}
		checked++
		entrypoint = entrypoint || hasMain
	}
	if checked == 0 {
		return append(checks, Finding{Name: "go_source", Detail: "В Go-модуле нет файлов .go с исходным кодом"})
	}
	checks = append(checks, Finding{Name: "go_source", Passed: true, Detail: fmt.Sprintf("Проверено файлов Go: %d", checked)})
	return append(checks, entrypointCheck(entrypoint))
}

func archiveSources(data []byte) (map[string]bool, []*zip.File, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("не удалось прочитать ZIP-архив")
	}
	if len(archive.File) > maxEntries {
		return nil, nil, fmt.Errorf("в ZIP больше %d элементов", maxEntries)
	}

	modules := make(map[string]bool)
	seen := make(map[string]bool)
	var sources []*zip.File
	var expanded uint64
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") {
			return nil, nil, fmt.Errorf("в ZIP обнаружен недопустимый путь")
		}
		mode := file.Mode()
		if mode.IsDir() {
			continue
		}
		if !mode.IsRegular() || seen[name] {
			return nil, nil, fmt.Errorf("в ZIP есть ссылка, специальный файл или повторяющийся путь")
		}
		seen[name] = true
		// В лимит распаковки входят и файлы, которые не нужны для проверки Go-кода.
		if file.UncompressedSize64 > maxExpanded-expanded {
			return nil, nil, fmt.Errorf("распакованный размер ZIP превышает %d МиБ", maxExpanded>>20)
		}
		expanded += file.UncompressedSize64
		if ignored(name) {
			continue
		}
		switch {
		case path.Base(name) == "go.mod":
			data, err := readEntry(file)
			if err != nil {
				return nil, nil, err
			}
			if hasModuleDirective(data) {
				modules[path.Dir(name)] = true
			}
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go"):
			sources = append(sources, file)
		}
	}
	return modules, sources, nil
}

func ignored(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") || part == "vendor" || part == "testdata" {
			return true
		}
	}
	return false
}

func hasModuleDirective(data []byte) bool {
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" && !strings.HasPrefix(fields[1], "//") {
			return true
		}
	}
	return false
}

func inModule(name string, modules map[string]bool) bool {
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		if modules[dir] {
			return true
		}
		if dir == "." {
			return false
		}
	}
}

func readEntry(file *zip.File) ([]byte, error) {
	if file.UncompressedSize64 > maxSourceBytes {
		return nil, fmt.Errorf("%s: файл превышает 1 МиБ", file.Name)
	}
	reader, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%s: не удалось открыть файл", file.Name)
	}
	defer reader.Close()

	data, err := io.ReadAll(io.LimitReader(reader, maxSourceBytes+1))
	if err != nil || len(data) > maxSourceBytes {
		return nil, fmt.Errorf("%s: не удалось прочитать файл в пределах 1 МиБ", file.Name)
	}
	return data, nil
}

func inspectSource(name string, data []byte) (bool, error) {
	if len(data) > maxSourceBytes {
		return false, fmt.Errorf("%s: файл превышает 1 МиБ", name)
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
	if err != nil {
		return false, fmt.Errorf("ошибка синтаксиса: %w", err)
	}
	if file.Name.Name != "main" {
		return false, nil
	}
	for _, decl := range file.Decls {
		function, ok := decl.(*ast.FuncDecl)
		if ok && function.Name.Name == "main" && function.Recv == nil && function.Body != nil &&
			function.Type.TypeParams.NumFields() == 0 && function.Type.Params.NumFields() == 0 &&
			function.Type.Results.NumFields() == 0 {
			return true, nil
		}
	}
	return false, nil
}

func entrypointCheck(found bool) Finding {
	if found {
		return Finding{Name: "entrypoint", Passed: true, Detail: "Найдена func main() в package main"}
	}
	return Finding{Name: "entrypoint", Detail: "Нет func main() без параметров и результата в package main"}
}
