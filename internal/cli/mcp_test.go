package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectMCP поднимает сервер с папкой проекта по умолчанию defaultDir (пустая
// строка - без неё) и возвращает подключённую к нему клиентскую сессию;
// транспорт - пара каналов в памяти.
func connectMCP(t *testing.T, defaultDir string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := newMCPServer(defaultDir).Connect(ctx, serverSide, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// callMCP вызывает инструмент и возвращает текст его ответа и признак ошибки.
func callMCP(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (text string, isError bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("вызов %s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: ожидался один блок содержимого, получено %d", name, len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: содержимое не текст: %T", name, res.Content[0])
	}
	return tc.Text, res.IsError
}

// callMCPInto вызывает инструмент, требует успеха и разбирает JSON-ответ в dst.
func callMCPInto(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, dst any) {
	t.Helper()
	text, isError := callMCP(t, cs, name, args)
	if isError {
		t.Fatalf("%s вернул ошибку: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), dst); err != nil {
		t.Fatalf("%s: ответ не JSON: %v\n%s", name, err, text)
	}
}

// mcpProject создаёт временную папку с файлами (ключи - пути через "/") и
// возвращает её путь.
func mcpProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// mcpRewrite перезаписывает файл новым содержимым и сдвигает его mtime на
// две секунды вперёд, чтобы index заметил изменение без пауз в тесте.
func mcpRewrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// mcpIndexReport вызывает инструмент index и возвращает отчёт.
func mcpIndexReport(t *testing.T, cs *mcp.ClientSession, args map[string]any) indexReport {
	t.Helper()
	var rep indexReport
	callMCPInto(t, cs, "index", args, &rep)
	return rep
}

// mcpSearchPaths вызывает search и возвращает пути результатов.
func mcpSearchPaths(t *testing.T, cs *mcp.ClientSession, args map[string]any) []string {
	t.Helper()
	var found searchResponseV2
	callMCPInto(t, cs, "search", args, &found)
	var paths []string
	for _, r := range found.Results {
		paths = append(paths, r.Path)
	}
	return paths
}

// inDir сообщает, что path лежит внутри папки dir.
func inDir(path, dir string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func TestMCPListsTools(t *testing.T) {
	res, err := connectMCP(t, "").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if want := tool.Name != "index"; readOnly != want {
			t.Errorf("инструмент %s: ReadOnlyHint=%v, ожидалось %v", tool.Name, readOnly, want)
		}
	}
	if got := strings.Join(names, ","); got != "index,search,show,status" {
		t.Errorf("инструменты = %s, ожидалось index,search,show,status", got)
	}
}

func TestMCPIndexSearchShow(t *testing.T) {
	dir := mcpProject(t, map[string]string{
		"a.md":     "# Alpha\n\nzebrafish swims here",
		"b.md":     "# Beta\n\nsomething else",
		"sub/c.md": "# Gamma\n\nthird file",
	})
	cs := connectMCP(t, "")

	rep := mcpIndexReport(t, cs, map[string]any{"dir": dir})
	if rep.Scanned != 3 || rep.Indexed != 3 || len(rep.Failed) != 0 {
		t.Errorf("отчёт index: scanned=%d indexed=%d failed=%v, ожидалось 3, 3 и без ошибок", rep.Scanned, rep.Indexed, rep.Failed)
	}
	if want := filepath.Join(dir, ".senso", "index.db"); rep.Database != want {
		t.Errorf("database = %q, ожидалось %q", rep.Database, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".senso", ".gitignore")); err != nil {
		t.Errorf("файл .senso/.gitignore не создан: %v", err)
	}

	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"dir": dir, "query": "zebrafish"}, &found)
	if len(found.Results) != 1 || !inDir(found.Results[0].Path, dir) || filepath.Base(found.Results[0].Path) != "a.md" {
		t.Fatalf("search вернул %+v, ожидался один результат a.md внутри %s", found.Results, dir)
	}

	// ref из выдачи search должен без изменений подходить инструменту show.
	ref := found.Results[0].Ref
	var shown showJSON
	callMCPInto(t, cs, "show", map[string]any{"dir": dir, "ref": ref}, &shown)
	if shown.Ref != ref || len(shown.Chunks) != 1 || !strings.Contains(shown.Chunks[0].Text, "zebrafish") {
		t.Errorf("show по ref из search: ref=%q (ожидался %q), чанки %+v", shown.Ref, ref, shown.Chunks)
	}
}

// Каждая папка живёт в своей базе: SENSO_DB и соседние проекты не влияют.
func TestMCPProjectsAreIsolated(t *testing.T) {
	envDB := filepath.Join(t.TempDir(), "shared.db")
	t.Setenv("SENSO_DB", envDB)
	a := mcpProject(t, map[string]string{
		"one.md": "common word and onlyinalpha",
		"two.md": "common again",
	})
	b := mcpProject(t, map[string]string{"x.md": "common word and onlyinbeta"})
	cs := connectMCP(t, "")
	mcpIndexReport(t, cs, map[string]any{"dir": a})
	mcpIndexReport(t, cs, map[string]any{"dir": b})

	for _, dir := range []string{a, b} {
		paths := mcpSearchPaths(t, cs, map[string]any{"dir": dir, "query": "common"})
		if len(paths) == 0 {
			t.Errorf("search в %s ничего не нашёл", dir)
		}
		for _, p := range paths {
			if !inDir(p, dir) {
				t.Errorf("search в %s вернул чужой путь %s", dir, p)
			}
		}
	}
	if paths := mcpSearchPaths(t, cs, map[string]any{"dir": a, "query": "onlyinbeta"}); len(paths) != 0 {
		t.Errorf("слово из B найдено в A: %v", paths)
	}
	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"dir": a, "query": "onlyinbeta"}, &found)
	if found.Results == nil {
		t.Error("results = null, ожидался пустой массив")
	}

	var st statusJSON
	callMCPInto(t, cs, "status", map[string]any{"dir": a}, &st)
	if st.Files != 2 {
		t.Errorf("status(A).Files = %d, ожидалось 2", st.Files)
	}
	if _, err := os.Stat(envDB); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("файл из SENSO_DB %s создан или недоступен: %v", envDB, err)
	}
}

// Подпапка проиндексированного проекта не наследует его индекс.
func TestMCPSubfolderDoesNotInheritIndex(t *testing.T) {
	dir := mcpProject(t, map[string]string{"sub/a.md": "hello world", "b.md": "hello"})
	cs := connectMCP(t, "")
	mcpIndexReport(t, cs, map[string]any{"dir": dir})

	sub := filepath.Join(dir, "sub")
	text, isError := callMCP(t, cs, "search", map[string]any{"dir": sub, "query": "hello"})
	if !isError || !strings.Contains(text, sub) {
		t.Errorf("search в подпапке: isError=%v, текст %q; ожидалась ошибка с путём %s", isError, text, sub)
	}
}

func TestMCPIndexIsIncremental(t *testing.T) {
	dir := mcpProject(t, map[string]string{
		"keep.md":   "stays untouched",
		"change.md": "old text oldmarker",
		"gone.md":   "goner gonemarker",
	})
	cs := connectMCP(t, "")
	args := map[string]any{"dir": dir}
	mcpIndexReport(t, cs, args)

	mcpRewrite(t, filepath.Join(dir, "change.md"), "new longer text newmarker")
	if err := os.WriteFile(filepath.Join(dir, "added.md"), []byte("fresh addedmarker"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "gone.md")); err != nil {
		t.Fatal(err)
	}

	rep := mcpIndexReport(t, cs, args)
	if rep.Indexed != 1 || rep.Updated != 1 || rep.Deleted != 1 {
		t.Errorf("второй index: indexed=%d updated=%d deleted=%d, ожидалось 1, 1, 1", rep.Indexed, rep.Updated, rep.Deleted)
	}
	if paths := mcpSearchPaths(t, cs, map[string]any{"dir": dir, "query": "addedmarker"}); len(paths) != 1 {
		t.Errorf("новый файл найден %d раз, ожидалось 1", len(paths))
	}
	if paths := mcpSearchPaths(t, cs, map[string]any{"dir": dir, "query": "gonemarker"}); len(paths) != 0 {
		t.Errorf("удалённый файл всё ещё в выдаче: %v", paths)
	}

	rep = mcpIndexReport(t, cs, args)
	if rep.Unchanged != rep.Scanned || rep.Indexed != 0 || rep.Updated != 0 {
		t.Errorf("третий index: scanned=%d unchanged=%d indexed=%d updated=%d, ожидалось без изменений", rep.Scanned, rep.Unchanged, rep.Indexed, rep.Updated)
	}
}

func TestMCPNotIndexedFolderIsToolError(t *testing.T) {
	dir := mcpProject(t, map[string]string{"a.md": "hello"})
	cs := connectMCP(t, "")
	for tool, args := range map[string]map[string]any{
		"search": {"dir": dir, "query": "hello"},
		"show":   {"dir": dir, "ref": filepath.Join(dir, "a.md") + "#0"},
		"status": {"dir": dir},
	} {
		text, isError := callMCP(t, cs, tool, args)
		if !isError || !strings.Contains(text, dir) {
			t.Errorf("%s без индекса: isError=%v, текст %q; ожидалась ошибка с путём %s", tool, isError, text, dir)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".senso")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("чтение создало .senso в папке без индекса: %v", err)
	}
}

func TestMCPDirValidation(t *testing.T) {
	dir := mcpProject(t, map[string]string{"a.md": "hello"})
	// Относительный путь указывает на существующую папку: отказ должен
	// вызывать именно относительность, а не отсутствие папки.
	t.Chdir(filepath.Dir(dir))
	cs := connectMCP(t, "")
	cases := map[string]map[string]any{
		"без dir":        {},
		"относительный":  {"dir": filepath.Base(dir)},
		"несуществующий": {"dir": filepath.Join(dir, "absent")},
		"путь к файлу":   {"dir": filepath.Join(dir, "a.md")},
	}
	for name, args := range cases {
		text, isError := callMCP(t, cs, "index", args)
		if !isError {
			t.Errorf("index, %s: ожидалась ошибка, ответ %q", name, text)
		}
		searchArgs := map[string]any{"query": "hello"}
		for k, v := range args {
			searchArgs[k] = v
		}
		text, isError = callMCP(t, cs, "search", searchArgs)
		if !isError {
			t.Errorf("search, %s: ожидалась ошибка, ответ %q", name, text)
		}
	}

	// Сессия после ошибок жива.
	rep := mcpIndexReport(t, cs, map[string]any{"dir": dir})
	if rep.Indexed != 1 {
		t.Errorf("index после ошибок: indexed=%d, ожидалось 1", rep.Indexed)
	}
}

func TestMCPDefaultFolder(t *testing.T) {
	a := mcpProject(t, map[string]string{"a.md": "hello fromalpha"})
	b := mcpProject(t, map[string]string{"b.md": "hello frombeta"})
	cs := connectMCP(t, a)

	if rep := mcpIndexReport(t, cs, nil); rep.Indexed != 1 || rep.Database != filepath.Join(a, ".senso", "index.db") {
		t.Errorf("index без dir: indexed=%d database=%q, ожидалась база в %s", rep.Indexed, rep.Database, a)
	}
	for _, p := range mcpSearchPaths(t, cs, map[string]any{"query": "fromalpha"}) {
		if !inDir(p, a) {
			t.Errorf("search без dir вернул путь %s вне %s", p, a)
		}
	}
	var st statusJSON
	callMCPInto(t, cs, "status", nil, &st)
	if st.Files != 1 || st.DB != filepath.Join(a, ".senso", "index.db") {
		t.Errorf("status без dir = %+v, ожидалась база папки по умолчанию", st)
	}

	mcpIndexReport(t, cs, map[string]any{"dir": b})
	paths := mcpSearchPaths(t, cs, map[string]any{"dir": b, "query": "frombeta"})
	if len(paths) != 1 || !inDir(paths[0], b) {
		t.Errorf("search с dir=B вернул %v, ожидался один путь внутри %s", paths, b)
	}
}

// index переиспользует правила отбора, с которыми построена база.
func TestMCPIndexKeepsStoredRules(t *testing.T) {
	dir := mcpProject(t, map[string]string{"a.md": "hello alpha", "b.txt": "hello beta"})
	indexIn(t, dir, "--ext", "md", ".")
	if _, err := os.Stat(filepath.Join(dir, ".senso", "index.db")); err != nil {
		t.Fatalf("база не лежит в папке проекта: %v", err)
	}
	cs := connectMCP(t, "")

	rep := mcpIndexReport(t, cs, map[string]any{"dir": dir})
	if rep.Scanned != 1 {
		t.Errorf("index: scanned=%d, ожидалось 1 (правило --ext md)", rep.Scanned)
	}
	var st statusJSON
	callMCPInto(t, cs, "status", map[string]any{"dir": dir}, &st)
	if st.Files != 1 {
		t.Errorf("status: files=%d, ожидался 1 (b.txt не должен появиться)", st.Files)
	}
}

// index обновляет базу с векторами с векторами той же моделью.
func TestMCPIndexKeepsVectors(t *testing.T) {
	down := false
	url := fakeOllama(t, &down)
	dir := mcpProject(t, map[string]string{"a.md": "hello alpha", "b.md": "hello beta"})
	indexIn(t, dir, "--embed", "--ollama", url, "--model", "test-model", ".")
	t.Setenv("OLLAMA_HOST", url)

	mcpRewrite(t, filepath.Join(dir, "a.md"), "hello alpha changedmarker")
	cs := connectMCP(t, "")
	rep := mcpIndexReport(t, cs, map[string]any{"dir": dir})
	if !rep.Vectors || rep.Updated != 1 || len(rep.Failed) != 0 {
		t.Errorf("index: vectors=%v updated=%d failed=%v, ожидалось true, 1 и без ошибок", rep.Vectors, rep.Updated, rep.Failed)
	}
	if model, _ := storedModel(t, dir); model != "test-model" {
		t.Errorf("в базе модель %q, ожидалась test-model", model)
	}

	var st statusJSON
	callMCPInto(t, cs, "status", map[string]any{"dir": dir}, &st)
	if st.Chunks == 0 || st.Vectors != st.Chunks {
		t.Errorf("status: векторов %d, чанков %d; ожидалось равное ненулевое число", st.Vectors, st.Chunks)
	}
	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"dir": dir, "query": "changedmarker", "mode": "hybrid"}, &found)
	if len(found.Results) == 0 {
		t.Error("search mode=hybrid не нашёл изменённый текст")
	}
}

// Индекс с векторами при недоступной Ollama не обновляется без векторов:
// index возвращает ошибку, а прежний индекс остаётся рабочим.
func TestMCPIndexFailsWhenOllamaIsDown(t *testing.T) {
	down := false
	url := fakeOllama(t, &down)
	dir := mcpProject(t, map[string]string{"a.md": "hello alpha", "b.md": "hello beta"})
	indexIn(t, dir, "--embed", "--ollama", url, "--model", "test-model", ".")
	t.Setenv("OLLAMA_HOST", url)

	mcpRewrite(t, filepath.Join(dir, "a.md"), "hello alpha changedmarker")
	down = true
	cs := connectMCP(t, dir)
	if text, isError := callMCP(t, cs, "index", nil); !isError || !strings.Contains(text, "test-model") {
		t.Errorf("index при недоступной Ollama: isError=%v, текст %q; ожидалась ошибка с именем модели", isError, text)
	}

	var st statusJSON
	callMCPInto(t, cs, "status", nil, &st)
	if st.Vectors != st.Chunks || st.Chunks != 2 {
		t.Errorf("после неудачного index: векторов %d, чанков %d; ожидалось по 2", st.Vectors, st.Chunks)
	}
	if paths := mcpSearchPaths(t, cs, map[string]any{"query": "alpha"}); len(paths) != 1 {
		t.Errorf("search после неудачного index вернул %v, ожидался один файл", paths)
	}
}

func TestMCPSearchWithoutMatchesReturnsEmptyResults(t *testing.T) {
	dir := mcpProject(t, map[string]string{"a.md": "chunk alpha"})
	cs := connectMCP(t, dir)
	mcpIndexReport(t, cs, nil)
	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"query": "zzzqqq"}, &found)
	if found.Results == nil || len(found.Results) != 0 {
		t.Errorf("results = %#v, ожидался пустой массив", found.Results)
	}
}

func TestMCPSearchReportsRelaxedQuery(t *testing.T) {
	dir := mcpProject(t, map[string]string{"a.md": "chunk alpha"})
	cs := connectMCP(t, dir)
	mcpIndexReport(t, cs, nil)
	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"query": "chunk zzzqqq"}, &found)
	if !found.Relaxed || len(found.Results) == 0 {
		t.Errorf("relaxed=%v, результатов %d; ожидался смягчённый запрос с совпадениями по слову chunk", found.Relaxed, len(found.Results))
	}
}

// Ошибки инструмента возвращаются клиенту как результат с isError, а не
// обрывают сессию: следующий вызов в той же сессии должен пройти.
func TestMCPToolErrors(t *testing.T) {
	dir := mcpProject(t, map[string]string{"doc.md": "chunk alpha\nchunk beta"})
	cs := connectMCP(t, dir)
	mcpIndexReport(t, cs, nil)
	filePath := filepath.Join(dir, "doc.md")

	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"search", map[string]any{"query": "chunk", "mode": "bogus"}, "bogus"},
		{"search", map[string]any{"query": "chunk", "mode": "hybrid"}, "senso index --embed"},
		{"search", map[string]any{"query": "chunk", "path": "*.{md"}, "glob"},
		{"search", map[string]any{"query": "chunk", "k": -1}, "-k"},
		{"show", map[string]any{"ref": filePath + "#99"}, "#99"},
		{"show", map[string]any{"ref": "no-hash"}, "#"},
	}
	for _, c := range cases {
		text, isError := callMCP(t, cs, c.tool, c.args)
		if !isError || !strings.Contains(text, c.want) {
			t.Errorf("%s %v: isError=%v, текст %q; ожидалась ошибка с %q", c.tool, c.args, isError, text, c.want)
		}
	}

	var st statusJSON
	callMCPInto(t, cs, "status", nil, &st)
}

func TestRunMCPRejectsBadArguments(t *testing.T) {
	cases := map[string][]string{
		"два аргумента":        {t.TempDir(), t.TempDir()},
		"несуществующая папка": {filepath.Join(t.TempDir(), "absent")},
	}
	for name, args := range cases {
		if _, ok := RunMCP(args).(*UsageError); !ok {
			t.Errorf("RunMCP, %s: ожидался UsageError", name)
		}
	}
}

func TestRunMCPRejectsDBFlag(t *testing.T) {
	err := RunMCP([]string{"--db", filepath.Join(t.TempDir(), "x.db")})
	if err == nil {
		t.Fatal("RunMCP с --db прошёл, ожидалась ошибка")
	}
	if _, ok := err.(*UsageError); !ok {
		t.Errorf("RunMCP с --db вернул %T (%v), ожидался UsageError", err, err)
	}
}
