package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"senso/internal/i18n"
	"senso/internal/version"
)

// mcpOptions - параметры подкоманды mcp.
type mcpOptions struct {
	DB string
}

// mcpFlagSet создаёт FlagSet подкоманды mcp без вызова Parse; используется
// и при разборе аргументов, и при построении справки.
func mcpFlagSet(opts *mcpOptions) *flag.FlagSet {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.DB, "db", "", i18n.T("path to the database file", "путь к файлу базы данных"))
	return fs
}

// RunMCP реализует подкоманду "mcp": сервер Model Context Protocol на
// stdin/stdout с инструментами search, show и status. Все инструменты только
// читают индекс; строит и обновляет его по-прежнему senso index.
//
// stdout занят протоколом, поэтому обработчики инструментов ничего не
// печатают: они вызывают те же функции, что и одноимённые команды, и
// возвращают их JSON-ответ. Сервер работает, пока клиент не закроет stdin.
func RunMCP(args []string) error {
	var opts mcpOptions
	fs := mcpFlagSet(&opts)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), commandHelpText(mcpUsageLine(), mcpSummary(), fs))
	}
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usagef(i18n.T("mcp: unknown arguments: %v", "mcp: неизвестные аргументы: %v"), rest)
	}
	return newMCPServer(opts.DB).Run(context.Background(), &mcp.StdioTransport{})
}

// mcpSearchInput - аргументы инструмента search. Описания полей читает
// модель на стороне клиента, поэтому они на английском.
type mcpSearchInput struct {
	Query      string `json:"query" jsonschema:"what to look for: a question or keywords in any language; put an exact phrase in double quotes"`
	K          int    `json:"k,omitempty" jsonschema:"number of chunks to return, default 10"`
	Mode       string `json:"mode,omitempty" jsonschema:"lexical (default), semantic or hybrid; semantic and hybrid need an index built with embeddings, see the status tool"`
	Path       string `json:"path,omitempty" jsonschema:"comma-separated glob patterns: keep only results with a matching path"`
	Ext        string `json:"ext,omitempty" jsonschema:"comma-separated file extensions: keep only results with a matching extension"`
	Exclude    string `json:"exclude,omitempty" jsonschema:"comma-separated glob patterns: drop results with a matching path"`
	MaxPerFile int    `json:"max_per_file,omitempty" jsonschema:"keep at most this many results per file, default no limit"`
}

// mcpShowInput - аргументы инструмента show.
type mcpShowInput struct {
	Ref    string `json:"ref" jsonschema:"chunk reference from a search result, in the form path#chunk"`
	Before int    `json:"before,omitempty" jsonschema:"number of preceding chunks of the same file to include"`
	After  int    `json:"after,omitempty" jsonschema:"number of following chunks of the same file to include"`
}

// newMCPServer собирает сервер с инструментами search, show и status над
// базой db (пустая строка - обычный поиск базы: SENSO_DB, затем
// .senso/index.db вверх от рабочего каталога). База открывается на каждый
// вызов, поэтому сервер видит индекс, созданный или обновлённый после его
// запуска.
func newMCPServer(db string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "senso", Version: version.Version()}, nil)
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search",
		Description: "Search the indexed files (documents, notes, code). Returns the best matching text chunks with file path, line range and a ref for the show tool. Each result is a snippet; when truncated is true, call show with its ref to read the whole chunk.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpSearchInput) (*mcp.CallToolResult, searchResponseV2, error) {
		resp, err := mcpSearch(ctx, db, in)
		return nil, resp, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "show",
		Description: "Read the full text of a chunk found by search, optionally with neighboring chunks of the same file. Neighboring chunks overlap.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpShowInput) (*mcp.CallToolResult, showJSON, error) {
		resp, err := mcpShow(ctx, db, in)
		return nil, resp, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "status",
		Description: "Describe the index: indexed roots, number of files and chunks, when it was built, and whether it has embeddings (mode) for semantic and hybrid search.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, statusJSON, error) {
		resp, err := mcpStatus(ctx, db)
		return nil, resp, err
	})

	return server
}

// mcpSearch выполняет инструмент search: тот же поиск и тот же ответ, что у
// senso search --format json-v2.
func mcpSearch(ctx context.Context, db string, in mcpSearchInput) (searchResponseV2, error) {
	// Значения по умолчанию (k, длина сниппета, адрес Ollama) берутся из
	// флагов search, чтобы инструмент и команда не расходились.
	var opts searchOptions
	searchFlagSet(&opts)
	opts.DB = db
	opts.Query = in.Query
	if in.K != 0 {
		opts.K = in.K
	}
	opts.Path, opts.Ext, opts.Exclude, opts.MaxPerFile = in.Path, in.Ext, in.Exclude, in.MaxPerFile
	switch in.Mode {
	case "", "lexical":
	case "semantic":
		opts.Semantic = true
	case "hybrid":
		opts.Hybrid = true
	default:
		return searchResponseV2{}, usagef(i18n.T(
			"mode %q is unknown, expected one of: lexical, semantic, hybrid",
			"mode %q неизвестен, ожидается одно из: lexical, semantic, hybrid"), in.Mode)
	}
	if opts.Query == "" {
		return searchResponseV2{}, usagef("%s", i18n.T("search: query text is required", "search: требуется текст запроса"))
	}
	if err := validateSearchOptions(opts); err != nil {
		return searchResponseV2{}, err
	}

	s, _, err := openStore(ctx, opts.DB)
	if err != nil {
		return searchResponseV2{}, err
	}
	defer s.Close()

	results, filter, relaxed, err := findResults(ctx, s, opts)
	if err != nil {
		return searchResponseV2{}, err
	}
	resp, err := buildSearchResponseV2(ctx, s, results, opts, filter)
	if err != nil {
		return searchResponseV2{}, err
	}
	resp.Relaxed = relaxed
	return resp, nil
}

// mcpShow выполняет инструмент show: тот же ответ, что у senso show --json.
func mcpShow(ctx context.Context, db string, in mcpShowInput) (showJSON, error) {
	if in.Before < 0 || in.After < 0 {
		return showJSON{}, usagef("%s", i18n.T("before and after cannot be negative", "before и after не могут быть отрицательными"))
	}
	path, seq, err := parseRef(in.Ref)
	if err != nil {
		return showJSON{}, err
	}
	opts := showOptions{Ref: in.Ref, DB: db, Before: in.Before, After: in.After, Path: path, Seq: seq}

	s, _, err := openStore(ctx, opts.DB)
	if err != nil {
		return showJSON{}, err
	}
	defer s.Close()

	chunks, stale, reason, err := loadShow(ctx, s, opts)
	if err != nil {
		return showJSON{}, err
	}
	return newShowJSON(opts.Path, opts.Seq, chunks, stale, reason), nil
}

// mcpStatus выполняет инструмент status: тот же ответ, что у senso status
// --json.
func mcpStatus(ctx context.Context, db string) (statusJSON, error) {
	s, path, err := openStore(ctx, db)
	if err != nil {
		return statusJSON{}, err
	}
	defer s.Close()

	stats, dbSize, params, err := loadStatus(ctx, s, path)
	if err != nil {
		return statusJSON{}, err
	}
	return newStatusJSON(path, dbSize, stats, params), nil
}
