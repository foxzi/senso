package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectMCP поднимает сервер над базой db и возвращает подключённую к нему
// клиентскую сессию; транспорт - пара каналов в памяти.
func connectMCP(t *testing.T, db string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := newMCPServer(db).Connect(ctx, serverSide, nil); err != nil {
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

func TestMCPListsReadOnlyTools(t *testing.T) {
	dbPath, _ := mustBuildShowIndex(t)
	res, err := connectMCP(t, dbPath).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("инструмент %s не помечен как только читающий", tool.Name)
		}
	}
	if got := strings.Join(names, ","); got != "search,show,status" {
		t.Errorf("инструменты = %s, ожидалось search,show,status", got)
	}
}

func TestMCPSearchThenShow(t *testing.T) {
	dbPath, filePath := mustBuildShowIndex(t)
	cs := connectMCP(t, dbPath)

	var found searchResponseV2
	callMCPInto(t, cs, "search", map[string]any{"query": "chunk", "k": 2}, &found)
	if len(found.Results) != 2 {
		t.Fatalf("search вернул %d результатов, ожидалось 2 (k=2)", len(found.Results))
	}
	if found.Mode != "lexical" || found.Results[0].Path != filePath {
		t.Errorf("mode=%q path=%q, ожидалось lexical и %q", found.Mode, found.Results[0].Path, filePath)
	}

	// ref из выдачи search должен без изменений подходить инструменту show.
	var shown showJSON
	callMCPInto(t, cs, "show", map[string]any{"ref": fmt.Sprintf("%s#2", filePath), "before": 1, "after": 1}, &shown)
	if len(shown.Chunks) != 3 || shown.Chunks[1].Text != "chunk text 2" {
		t.Errorf("show вернул %+v, ожидались чанки 1-3 с текстом \"chunk text 2\" посередине", shown.Chunks)
	}
	callMCPInto(t, cs, "show", map[string]any{"ref": found.Results[0].Ref}, &shown)
	if shown.Ref != found.Results[0].Ref || len(shown.Chunks) != 1 {
		t.Errorf("show по ref из search: ref=%q, чанков %d", shown.Ref, len(shown.Chunks))
	}
}

func TestMCPSearchWithoutMatchesReturnsEmptyResults(t *testing.T) {
	dbPath, _ := mustBuildShowIndex(t)
	var found searchResponseV2
	callMCPInto(t, connectMCP(t, dbPath), "search", map[string]any{"query": "zzzqqq"}, &found)
	if found.Results == nil || len(found.Results) != 0 {
		t.Errorf("results = %#v, ожидался пустой массив", found.Results)
	}
}

func TestMCPSearchReportsRelaxedQuery(t *testing.T) {
	dbPath, _ := mustBuildShowIndex(t)
	var found searchResponseV2
	callMCPInto(t, connectMCP(t, dbPath), "search", map[string]any{"query": "chunk zzzqqq"}, &found)
	if !found.Relaxed || len(found.Results) == 0 {
		t.Errorf("relaxed=%v, результатов %d; ожидался смягчённый запрос с совпадениями по слову chunk", found.Relaxed, len(found.Results))
	}
}

func TestMCPStatus(t *testing.T) {
	dbPath, _ := mustBuildShowIndex(t)
	var st statusJSON
	callMCPInto(t, connectMCP(t, dbPath), "status", nil, &st)
	if st.DB != dbPath || st.Files != 1 || st.Chunks != 5 || st.Mode != "lexical" {
		t.Errorf("status = %+v, ожидалось db=%s, 1 файл, 5 чанков, lexical", st, dbPath)
	}
}

// Ошибки инструмента возвращаются клиенту как результат с isError, а не
// обрывают сессию: следующий вызов в той же сессии должен пройти.
func TestMCPToolErrors(t *testing.T) {
	dbPath, filePath := mustBuildShowIndex(t)
	cs := connectMCP(t, dbPath)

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

func TestMCPMissingIndexIsToolError(t *testing.T) {
	cs := connectMCP(t, filepath.Join(t.TempDir(), "absent.db"))
	for tool, args := range map[string]map[string]any{
		"search": {"query": "x"},
		"show":   {"ref": "/tmp/doc.txt#0"},
		"status": nil,
	} {
		text, isError := callMCP(t, cs, tool, args)
		if !isError || !strings.Contains(text, "senso index") {
			t.Errorf("%s без индекса: isError=%v, текст %q", tool, isError, text)
		}
	}
}

func TestRunMCPRejectsArguments(t *testing.T) {
	if _, ok := RunMCP([]string{"extra"}).(*UsageError); !ok {
		t.Error("RunMCP с позиционным аргументом должен вернуть UsageError")
	}
}
