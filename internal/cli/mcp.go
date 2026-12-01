package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"senso/internal/dbpath"
	"senso/internal/i18n"
	"senso/internal/store"
	"senso/internal/version"
)

// mcpFlagSet создаёт FlagSet подкоманды mcp без вызова Parse; используется
// и при разборе аргументов, и при построении справки. Флагов у команды нет,
// в том числе --db: базу определяет папка проекта, см. RunMCP.
func mcpFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// RunMCP реализует подкоманду "mcp": сервер Model Context Protocol на
// stdin/stdout с инструментами index, search, show и status.
//
// Каждый инструмент работает с одной папкой проекта, и её индекс - всегда
// <папка>/.senso/index.db. В отличие от остальных команд сервер не ищет
// .senso вверх по дереву, не читает SENSO_DB и не принимает --db: иначе
// один сервер, обслуживающий несколько проектов, сложил бы их в общую базу
// или читал бы чужую. Папку задаёт аргумент dir инструмента; необязательный
// аргумент команды задаёт папку по умолчанию.
//
// stdout занят протоколом, поэтому обработчики инструментов ничего не
// печатают: они вызывают те же функции, что и одноимённые команды, и
// возвращают их JSON-ответ. Сервер работает, пока клиент не закроет stdin.
func RunMCP(args []string) error {
	fs := mcpFlagSet()
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), commandHelpText(mcpUsageLine(), mcpSummary(), fs))
	}
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 1 {
		return usagef("%s", i18n.T(
			"at most one argument is expected - the default project folder",
			"ожидается не более одного аргумента - папка проекта по умолчанию",
		))
	}
	defaultDir := ""
	if len(rest) == 1 {
		if defaultDir, err = filepath.Abs(rest[0]); err != nil {
			return err
		}
		if err := checkProjectDir(defaultDir); err != nil {
			return err
		}
	}
	return newMCPServer(defaultDir).Run(context.Background(), &mcp.StdioTransport{})
}

// mcpIndexInput - аргументы инструмента index.
type mcpIndexInput struct {
	Dir string `json:"dir,omitempty" jsonschema:"absolute path of the project folder; its index is <dir>/.senso/index.db and is never shared with other folders. Optional only when the server was started with a default folder"`
}

// mcpStatusInput - аргументы инструмента status.
type mcpStatusInput struct {
	Dir string `json:"dir,omitempty" jsonschema:"absolute path of the project folder; its index is <dir>/.senso/index.db and is never shared with other folders. Optional only when the server was started with a default folder"`
}

// mcpSearchInput - аргументы инструмента search. Описания полей читает
// модель на стороне клиента, поэтому они на английском.
type mcpSearchInput struct {
	Dir        string `json:"dir,omitempty" jsonschema:"absolute path of the project folder; its index is <dir>/.senso/index.db and is never shared with other folders. Optional only when the server was started with a default folder"`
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
	Dir    string `json:"dir,omitempty" jsonschema:"absolute path of the project folder; its index is <dir>/.senso/index.db and is never shared with other folders. Optional only when the server was started with a default folder"`
	Ref    string `json:"ref" jsonschema:"chunk reference from a search result, in the form path#chunk"`
	Before int    `json:"before,omitempty" jsonschema:"number of preceding chunks of the same file to include"`
	After  int    `json:"after,omitempty" jsonschema:"number of following chunks of the same file to include"`
}

// newMCPServer собирает сервер с инструментами index, search, show и status.
// defaultDir - папка проекта для вызовов без аргумента dir; пустая строка
// делает dir обязательным. База открывается на каждый вызов, поэтому сервер
// видит индекс, созданный или обновлённый после его запуска.
func newMCPServer(defaultDir string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "senso", Version: version.Version()}, nil)
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	// project возвращает папку проекта вызова и путь к её базе.
	project := func(dir string) (string, string, error) {
		if dir == "" {
			dir = defaultDir
		}
		if dir == "" {
			return "", "", usagef("%s", i18n.T(
				"dir is required: the absolute path of the project folder",
				"требуется dir: абсолютный путь к папке проекта",
			))
		}
		if !filepath.IsAbs(dir) {
			return "", "", usagef(i18n.T("dir must be an absolute path, got %q", "dir должен быть абсолютным путём, получено %q"), dir)
		}
		dir = filepath.Clean(dir)
		if err := checkProjectDir(dir); err != nil {
			return "", "", err
		}
		return dir, dbpath.InDir(dir), nil
	}
	// Две индексации одной базы одновременно упёрлись бы в блокировку
	// SQLite, поэтому вызовы index идут по одному.
	var indexing sync.Mutex

	notDestructive := false
	mcp.AddTool(server, &mcp.Tool{
		Name:        "index",
		Description: "Build or refresh the search index of a project folder. Incremental: only new and changed files are read, files deleted from disk are removed from the index. Call it before the first search in a folder and again whenever its files may have changed. Returns a report with counts of scanned, indexed, updated, unchanged, deleted and failed files.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive, IdempotentHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpIndexInput) (*mcp.CallToolResult, *indexReport, error) {
		dir, _, err := project(in.Dir)
		if err != nil {
			return nil, nil, err
		}
		indexing.Lock()
		defer indexing.Unlock()
		rep, err := mcpIndex(ctx, dir)
		return nil, rep, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search",
		Description: "Search the indexed files (documents, notes, code) of a project folder. Returns the best matching text chunks with file path, line range and a ref for the show tool. Each result is a snippet; when truncated is true, call show with its ref to read the whole chunk. Warnings file_modified and file_missing mean the index is out of date: call index.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpSearchInput) (*mcp.CallToolResult, searchResponseV2, error) {
		dir, db, err := project(in.Dir)
		if err != nil {
			return nil, searchResponseV2{}, err
		}
		resp, err := mcpSearch(ctx, db, in)
		return nil, resp, mcpNoIndex(err, dir)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "show",
		Description: "Read the full text of a chunk found by search, optionally with neighboring chunks of the same file. Neighboring chunks overlap. Pass the same dir as in search.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpShowInput) (*mcp.CallToolResult, showJSON, error) {
		dir, db, err := project(in.Dir)
		if err != nil {
			return nil, showJSON{}, err
		}
		resp, err := mcpShow(ctx, db, in)
		return nil, resp, mcpNoIndex(err, dir)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "status",
		Description: "Describe the index of a project folder: number of files and chunks, when it was built, and whether it has embeddings (mode) for semantic and hybrid search.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpStatusInput) (*mcp.CallToolResult, statusJSON, error) {
		dir, db, err := project(in.Dir)
		if err != nil {
			return nil, statusJSON{}, err
		}
		resp, err := mcpStatus(ctx, db)
		return nil, resp, mcpNoIndex(err, dir)
	})

	return server
}

// checkProjectDir проверяет, что dir - существующая папка.
func checkProjectDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return usagef(i18n.T("project folder %s: %v", "папка проекта %s: %v"), dir, err)
	}
	if !info.IsDir() {
		return usagef(i18n.T("%s is not a folder", "%s не папка"), dir)
	}
	return nil
}

// mcpNoIndex заменяет ошибку "индекс не найден" подсказкой для клиента MCP:
// совет запустить senso index ему не помогает, у него есть инструмент index.
func mcpNoIndex(err error, dir string) error {
	if errorCode(err) == errCodeNoIndex {
		return fmt.Errorf(i18n.T(
			"folder %s is not indexed yet: call the index tool with this dir first",
			"папка %s ещё не проиндексирована: сначала вызовите инструмент index с этим dir",
		), dir)
	}
	return err
}

// mcpIndex выполняет инструмент index: индексирует папку dir в её
// собственную базу dir/.senso/index.db, создавая базу при первом вызове.
//
// У инструмента нет параметров индексации. Новая база строится с
// параметрами senso index по умолчанию, без векторов. Существующая
// обновляется так, как была построена: с сохранёнными правилами отбора
// файлов и нарезки, а если в ней есть векторы - той же моделью через
// Ollama. Обновление без векторов молча оставило бы изменённые файлы вне
// семантического поиска.
func mcpIndex(ctx context.Context, dir string) (*indexReport, error) {
	dbCtx := context.Background()

	var opts indexOptions
	indexFlagSet(&opts)
	opts.Path = dir
	opts.Quiet = true

	dbPath, err := dbpath.CreateIn(dir)
	if err != nil {
		return nil, err
	}
	s, err := store.Open(dbCtx, dbPath)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.CheckSchema(dbCtx); err != nil {
		return nil, err
	}

	initialized, err := s.Initialized(dbCtx)
	if err != nil {
		return nil, err
	}
	if initialized {
		stored := checkOptions{indexOptions: opts}
		if err := applyStoredParams(dbCtx, s, &stored); err != nil {
			return nil, err
		}
		opts = stored.indexOptions

		model, _, err := s.Meta(dbCtx)
		if err != nil {
			return nil, err
		}
		if model != "" {
			opts.Embed = true
			opts.Model = model
			if opts.QueryPrefix, err = s.GetMeta(dbCtx, "query_prefix"); err != nil {
				return nil, err
			}
			if opts.DocPrefix, err = s.GetMeta(dbCtx, "doc_prefix"); err != nil {
				return nil, err
			}
		}
	}

	return buildIndex(ctx, s, dbPath, opts)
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
