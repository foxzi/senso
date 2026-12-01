package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"senso/internal/embed"
	"senso/internal/i18n"
	"senso/internal/store"
	"senso/internal/text"
)

// searchOptions хранит разобранные флаги и текст запроса команды search.
type searchOptions struct {
	Query string

	DB          string
	K           int
	Format      string
	JSON        bool
	PathsOnly   bool
	Snippet     int
	Semantic    bool
	Hybrid      bool
	Ollama      string
	QueryPrefix string

	Path    string
	Ext     string
	Exclude string
	Root    string

	Deduplicate bool
	MaxPerFile  int
}

// searchFlagSet создаёт FlagSet подкоманды search, объявляет в opts все её
// флаги и возвращает FlagSet без вызова Parse. Используется как при разборе
// аргументов, так и при построении текста справки - это единственное место,
// где перечислены флаги search.
func searchFlagSet(opts *searchOptions) *flag.FlagSet {
	defaultOllama := os.Getenv("OLLAMA_HOST")
	if defaultOllama == "" {
		defaultOllama = "http://localhost:11434"
	}

	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.DB, "db", "", i18n.T("path to the database file", "путь к файлу базы данных"))
	fs.IntVar(&opts.K, "k", 10, i18n.T("number of chunks to return", "число возвращаемых чанков"))
	fs.StringVar(&opts.Format, "format", "", i18n.T("output format: text, json, json-v2 or paths; json-v2 adds the query context, ranks, refs for senso show and warnings", "формат вывода: text, json, json-v2 или paths; json-v2 добавляет контекст запроса, ранги, ссылки для senso show и предупреждения"))
	fs.BoolVar(&opts.JSON, "json", false, i18n.T("print results as JSON (same as --format json)", "вывести результаты в формате JSON (то же, что --format json)"))
	fs.BoolVar(&opts.PathsOnly, "paths-only", false, i18n.T("print only unique file paths (same as --format paths)", "вывести только уникальные пути файлов (то же, что --format paths)"))
	fs.IntVar(&opts.Snippet, "snippet", 500, i18n.T("length of the text snippet in results, in runes", "длина фрагмента текста в результатах, в рунах"))
	// --path/--ext/--exclude/--root фильтруют уже найденные результаты, а не
	// список файлов при индексации (в отличие от одноимённых флагов index),
	// поэтому применяются одинаково в lexical, semantic и hybrid режимах.
	fs.StringVar(&opts.Path, "path", "", i18n.T("comma-separated list of glob patterns: only results with a matching path are kept", "список glob-шаблонов через запятую: остаются только результаты с подходящим путём"))
	fs.StringVar(&opts.Ext, "ext", "", i18n.T("comma-separated list of file extensions: only results with a matching extension are kept", "список расширений файлов через запятую: остаются только результаты с подходящим расширением"))
	fs.StringVar(&opts.Exclude, "exclude", "", i18n.T("comma-separated list of glob patterns: results with a matching path are dropped (takes priority over --path)", "список glob-шаблонов через запятую: результаты с подходящим путём отбрасываются (имеет приоритет над --path)"))
	fs.StringVar(&opts.Root, "root", "", i18n.T("keep only results inside this indexed root (see senso status)", "оставить только результаты внутри этого проиндексированного корня (см. senso status)"))
	// --deduplicate и --max-per-file - постобработка объединённой выдачи
	// (после фильтров и, в гибридном режиме, после fuseRRF), см.
	// postProcessResults в searchdedup.go.
	fs.BoolVar(&opts.Deduplicate, "deduplicate", false, i18n.T("suppress neighboring overlapping chunks of the same file", "подавлять соседние перекрывающиеся чанки одного файла"))
	fs.IntVar(&opts.MaxPerFile, "max-per-file", 0, i18n.T("keep at most N results per file, 0 = no limit", "оставить не более N результатов на файл, 0 = без ограничения"))
	fs.BoolVar(&opts.Semantic, "semantic", false, i18n.T("search by vectors instead of lexical search (requires an index built with senso index --embed, and Ollama available)", "искать по векторам вместо лексического поиска (требует индекса, построенного с senso index --embed, и доступной Ollama)"))
	// --hybrid объединяет лексический и семантический поиск через RRF (см.
	// fuseRRF). Score в результатах этого режима - ранг RRF, а не показатель
	// релевантности лексического или семантического поиска: сравнивать его
	// со score из других режимов нельзя.
	fs.BoolVar(&opts.Hybrid, "hybrid", false, i18n.T("combine lexical and semantic results (requires --embed index)", "объединить лексический и семантический результаты (нужен индекс с --embed)"))
	fs.StringVar(&opts.Ollama, "ollama", defaultOllama, i18n.T("Ollama server address (only applies with --semantic and --hybrid)", "адрес сервера Ollama (действует только с --semantic и --hybrid)"))
	fs.StringVar(&opts.QueryPrefix, "query-prefix", "", i18n.T("prefix for the search query (only applies with --semantic and --hybrid); defaults to the prefix saved during indexing (senso index --embed --query-prefix)", "префикс для поискового запроса (действует только с --semantic и --hybrid); по умолчанию берётся префикс, сохранённый при индексации (senso index --embed --query-prefix)"))
	return fs
}

// parseSearchArgs разбирает аргументы командной строки подкоманды search.
func parseSearchArgs(args []string) (searchOptions, error) {
	var opts searchOptions

	fs := searchFlagSet(&opts)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), commandHelpText(searchUsageLine(), searchSummary(), fs))
	}

	rest, err := parseArgs(fs, args)
	if err != nil {
		return searchOptions{}, err
	}

	opts.Query = strings.Join(rest, " ")
	if err := validateSearchOptions(opts); err != nil {
		return searchOptions{}, err
	}

	return opts, nil
}

// validateSearchOptions проверяет уже заполненные параметры поиска. Общая
// для search и для инструмента search сервера MCP, у которого параметры
// приходят не из флагов.
func validateSearchOptions(opts searchOptions) error {
	if opts.Query == "" {
		return usagef("%s", i18n.T("search: query text is required", "search: требуется текст запроса"))
	}
	if opts.K <= 0 {
		return usagef("%s", i18n.T("-k must be greater than 0", "-k должен быть больше 0"))
	}
	if opts.Snippet < 0 {
		return usagef("%s", i18n.T("--snippet cannot be negative", "--snippet не может быть отрицательным"))
	}
	if opts.JSON && opts.PathsOnly {
		return usagef("%s", i18n.T("--json and --paths-only cannot be used together", "--json и --paths-only нельзя использовать одновременно"))
	}
	if opts.Format != "" {
		if opts.JSON || opts.PathsOnly {
			return usagef("%s", i18n.T("--format cannot be combined with --json or --paths-only", "--format нельзя использовать вместе с --json или --paths-only"))
		}
		if !containsString(searchFormats, opts.Format) {
			return usagef(i18n.T("--format %q is unknown, expected one of: %s", "--format %q неизвестен, ожидается одно из: %s"), opts.Format, strings.Join(searchFormats, ", "))
		}
	}
	if opts.Semantic && opts.Hybrid {
		return usagef("%s", i18n.T("use either --semantic or --hybrid, not both", "укажите либо --semantic, либо --hybrid, но не оба"))
	}
	if opts.MaxPerFile < 0 {
		return usagef("%s", i18n.T("--max-per-file cannot be negative", "--max-per-file не может быть отрицательным"))
	}
	if err := validateGlobs("path", opts.Path); err != nil {
		return err
	}
	if err := validateGlobs("exclude", opts.Exclude); err != nil {
		return err
	}

	return nil
}

// RunSearch реализует подкоманду "search": находит чанки, релевантные
// текстовому запросу, и печатает их в stdout. По умолчанию используется
// лексический поиск (без обращения к Ollama); с флагом --semantic - поиск
// по векторам.
func RunSearch(args []string) error {
	ctx := context.Background()

	opts, err := parseSearchArgs(args)
	if err != nil {
		return err
	}

	err = runSearch(ctx, opts)
	if err != nil && opts.outputFormat() == formatJSONV2 {
		// В машинном формате и ошибка машинная: агент читает stdout и
		// получает стабильный код, а не разбирает текст из stderr.
		// Ошибку самой печати игнорируем - вернуть надо исходную,
		// человекочитаемое сообщение всё равно напечатает main.
		_ = printSearchErrorJSONV2(err)
	}
	return err
}

// runSearch выполняет поиск и печатает результат в выбранном формате.
func runSearch(ctx context.Context, opts searchOptions) error {
	s, _, err := openStore(ctx, opts.DB)
	if err != nil {
		return err
	}
	defer s.Close()

	results, filter, relaxed, err := findResults(ctx, s, opts)
	if err != nil {
		return err
	}

	// json-v2 несёт предупреждения о свежести внутри ответа, остальным
	// форматам они печатаются в stderr.
	format := opts.outputFormat()
	if format != formatJSONV2 {
		if relaxed {
			fmt.Fprintln(os.Stderr, i18n.T(
				"senso: nothing matches all the words of the query; showing matches for any of them",
				"senso: нет совпадений со всеми словами запроса; показаны совпадения с любым из них"))
		}
		if err := warnStaleResults(ctx, s, results); err != nil {
			return err
		}
	}

	switch format {
	case formatJSONV2:
		return printSearchJSONV2(ctx, s, results, opts, filter, relaxed)
	case formatJSON:
		return printSearchJSON(results, opts.Query, opts.Snippet)
	case formatPaths:
		printSearchPaths(results)
	default:
		printSearchText(results, opts.Query, opts.Snippet)
	}
	return nil
}

// findResults выполняет запрос opts по открытому индексу и возвращает не
// более opts.K результатов, фильтр, которым они отобраны, и признак
// смягчённого запроса. Ничего не печатает.
func findResults(ctx context.Context, s *store.Store, opts searchOptions) ([]store.Result, *resultFilter, bool, error) {
	roots, err := s.Roots(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	filter, err := newResultFilter(opts.Path, opts.Ext, opts.Exclude, opts.Root, roots)
	if err != nil {
		return nil, nil, false, err
	}

	results, relaxed, err := runSearchQuery(ctx, s, opts, filter)
	if err != nil {
		return nil, nil, false, err
	}
	if len(results) > opts.K {
		results = results[:opts.K]
	}
	return results, filter, relaxed, nil
}

// outputFormat возвращает итоговый формат вывода. --format задаёт его
// явно; исторические --json и --paths-only остаются короткими псевдонимами
// своих форматов, чтобы уже написанные вызовы senso не пришлось менять.
func (o searchOptions) outputFormat() string {
	switch {
	case o.Format != "":
		return o.Format
	case o.JSON:
		return formatJSON
	case o.PathsOnly:
		return formatPaths
	default:
		return formatText
	}
}

// containsString сообщает, есть ли значение в списке.
func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// filterPoolMultiplier и filterPoolMinimum задают размер расширенного пула
// кандидатов, который запрашивается у store, когда активна хотя бы одна
// постобработка результатов - фильтры (--path/--ext/--exclude/--root),
// --deduplicate или --max-per-file (см. needsExpandedPool). Постобработка
// отбрасывает часть кандидатов, поэтому без расширения пула после неё
// могло бы остаться меньше -k результатов, даже если подходящих чанков в
// базе достаточно. Множитель 10 - грубая эвристика: типичная постобработка
// (расширение, поддиректория, дедуп соседних чанков) не отбрасывает
// настолько большую долю кандидатов, чтобы пул её не покрыл.
const (
	filterPoolMultiplier = 10
	filterPoolMinimum    = 100
)

// searchPoolSize возвращает число кандидатов, которое нужно запросить у
// store перед постобработкой результатов: без активной постобработки -
// ровно k, с ней - расширенный пул (см. filterPoolMultiplier/filterPoolMinimum).
// expand сообщает, активна ли постобработка - см. needsExpandedPool.
func searchPoolSize(k int, expand bool) int {
	if !expand {
		return k
	}
	pool := k * filterPoolMultiplier
	if pool < filterPoolMinimum {
		pool = filterPoolMinimum
	}
	return pool
}

// filterResults применяет filter к results, сохраняя исходный порядок.
// Неактивный (или nil) filter возвращает results без изменений.
func filterResults(results []store.Result, filter *resultFilter) []store.Result {
	if !filter.Active() {
		return results
	}
	out := make([]store.Result, 0, len(results))
	for _, r := range results {
		if filter.Match(r.Path) {
			out = append(out, r)
		}
	}
	return out
}

// runSearchQuery выбирает режим поиска (lexical/semantic/hybrid) согласно
// opts, применяет filter к результатам и затем постобработку - дедуп и
// --max-per-file (см. postProcessResults в searchdedup.go). Гибридный режим
// фильтрует список каждого источника до fuseRRF (см. searchHybrid), поэтому
// здесь для него повторная фильтрация не нужна.
//
// Лексический запрос строгий: чанк должен содержать все его слова. Если
// после фильтров так не нашлось ничего, запрос повторяется в смягчённом
// виде - достаточно любого из слов, - и relaxed сообщает, что выдача
// получена им. Пустой ответ на длинный запрос бесполезен, а лишнее слово
// в запросе - частая причина пустой выдачи.
func runSearchQuery(ctx context.Context, s *store.Store, opts searchOptions, filter *resultFilter) (results []store.Result, relaxed bool, err error) {
	if opts.Hybrid {
		results, err = searchHybrid(ctx, s, opts, filter)
		return results, false, err
	}

	pool := searchPoolSize(opts.K, needsExpandedPool(filter, opts))
	if opts.Semantic {
		results, err = searchSemantic(ctx, s, opts, pool)
	} else {
		results, err = s.SearchLexical(ctx, opts.Query, pool)
	}
	if err != nil {
		return nil, false, err
	}
	results = filterResults(results, filter)

	if len(results) == 0 && !opts.Semantic {
		results, err = s.SearchLexicalAny(ctx, opts.Query, pool)
		if err != nil {
			return nil, false, err
		}
		results = filterResults(results, filter)
		relaxed = len(results) > 0
	}
	return postProcessResults(results, opts), relaxed, nil
}

// searchSemantic выполняет поиск по векторам: проверяет наличие векторов в
// базе, получает эмбеддинг запроса от Ollama и вызывает store.Search.
// k - число результатов, которое надо получить (для обычного семантического
// поиска это opts.K, для гибридного - расширенный пул кандидатов).
func searchSemantic(ctx context.Context, s *store.Store, opts searchOptions, k int) ([]store.Result, error) {
	hasVectors, err := s.HasVectors(ctx)
	if err != nil {
		return nil, err
	}
	if !hasVectors {
		return nil, withCode(errCodeNoVectors, errors.New(i18n.T("no vectors in the database: run \"senso index --embed\" to build them", "в базе нет векторов: запустите \"senso index --embed\" для их построения")))
	}

	model, _, err := s.Meta(ctx)
	if err != nil {
		return nil, err
	}

	queryPrefix := opts.QueryPrefix
	if queryPrefix == "" {
		queryPrefix, err = s.GetMeta(ctx, "query_prefix")
		if err != nil {
			return nil, err
		}
	}

	client := embed.New(opts.Ollama, model)
	queryText := text.Normalize(queryPrefix + opts.Query)
	vectors, err := client.Embed(context.Background(), []string{queryText})
	if err != nil {
		return nil, withCode(errCodeEmbedFailed, fmt.Errorf(i18n.T("failed to get query embedding from ollama (%s, model %s): %w", "не удалось получить эмбеддинг запроса от Ollama (%s, модель %s): %w"), opts.Ollama, model, err))
	}
	if len(vectors) != 1 {
		return nil, withCode(errCodeEmbedFailed, fmt.Errorf(i18n.T("ollama returned %d vectors for 1 query", "Ollama вернула %d векторов для 1 запроса"), len(vectors)))
	}
	vector := vectors[0]
	embed.Normalize(vector)

	return s.Search(ctx, vector, k)
}

// searchHybrid объединяет лексический и семантический поиск с помощью
// Reciprocal Rank Fusion: у каждого источника запрашивается расширенный пул
// кандидатов, чтобы слияние не упиралось в то, что итоговые top-K одного
// метода не пересекаются с top-K другого. При активной постобработке
// (фильтры, --deduplicate, --max-per-file) пул дополнительно расширяется до
// searchPoolSize (какой из двух пулов больше), а каждый список фильтруется
// до fuseRRF - иначе RRF тратил бы ранги на кандидатов, которые в любом
// случае будут отброшены. fuseRRF вызывается с тем же пулом, а не с opts.K,
// чтобы дедуп и --max-per-file применялись до финального отбора top-K
// (см. postProcessResults) и не срезали результаты раньше времени.
func searchHybrid(ctx context.Context, s *store.Store, opts searchOptions, filter *resultFilter) ([]store.Result, error) {
	pool := opts.K * 4
	if pool < 50 {
		pool = 50
	}
	if fp := searchPoolSize(opts.K, needsExpandedPool(filter, opts)); fp > pool {
		pool = fp
	}

	lexical, err := s.SearchLexical(ctx, opts.Query, pool)
	if err != nil {
		return nil, err
	}
	semantic, err := searchSemantic(ctx, s, opts, pool)
	if err != nil {
		return nil, err
	}

	lexical = filterResults(lexical, filter)
	semantic = filterResults(semantic, filter)

	fused := fuseRRF([][]store.Result{lexical, semantic}, pool)
	return postProcessResults(fused, opts), nil
}

// rrfK - сглаживающая константа Reciprocal Rank Fusion. Значение 60 взято
// из исходной статьи Cormack et al. и на практике почти не требует подбора.
const rrfK = 60

// fuseRRF объединяет несколько ранжированных списков результатов методом
// Reciprocal Rank Fusion: вклад результата на позиции i (0-based) любого
// списка равен 1/(rrfK + i + 1), вклады по спискам суммируются. Результаты
// сопоставляются по паре (Path, Seq). Итог сортируется по убыванию
// суммарного вклада, при равенстве - по Path, затем по Seq, для
// детерминированности порядка. Возвращается не более k результатов; в поле
// Score записывается суммарный вклад RRF - ранговый показатель, несравнимый
// со score чисто лексического или чисто семантического поиска.
func fuseRRF(lists [][]store.Result, k int) []store.Result {
	type key struct {
		path string
		seq  int
	}

	fused := make(map[key]store.Result)
	scores := make(map[key]float64)

	for _, list := range lists {
		for i, r := range list {
			kk := key{path: r.Path, seq: r.Seq}
			if _, ok := fused[kk]; !ok {
				fused[kk] = r
			}
			scores[kk] += 1 / float64(rrfK+i+1)
		}
	}

	out := make([]store.Result, 0, len(fused))
	for kk, r := range fused {
		r.Score = scores[kk]
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Seq < out[j].Seq
	})

	if len(out) > k {
		out = out[:k]
	}
	return out
}

// formatChunkRef форматирует ссылку на чанк: путь с номером чанка через "#"
// и диапазон строк исходного файла. Если startLine == 0 (данных о строках
// нет), диапазон не печатается. Вынесена из formatResultHeader, чтобы
// команда show могла использовать тот же формат заголовка без показателя
// релевантности, который к show не относится.
func formatChunkRef(path string, seq, startLine, endLine int) string {
	if startLine == 0 {
		return fmt.Sprintf("%s#%d", path, seq)
	}
	return fmt.Sprintf("%s#%d  %d-%d", path, seq, startLine, endLine)
}

// formatResultHeader форматирует заголовочную строку одного результата
// поиска: ссылку на чанк (см. formatChunkRef) и показатель релевантности
// с тремя знаками после запятой (больше - релевантнее).
func formatResultHeader(path string, seq, startLine, endLine int, score float64) string {
	return fmt.Sprintf("%s  %.3f", formatChunkRef(path, seq, startLine, endLine), score)
}

// staleResultFile - файл из выдачи, разошедшийся с диском.
type staleResultFile struct {
	path   string
	reason string
}

// staleResultPaths проверяет свежесть файлов выдачи: по одной проверке на
// уникальный путь, в порядке первого появления пути в results. Проверяются
// только попавшие в выдачу файлы, а не весь индекс - поиск не должен
// платить обходом дерева за диагностику.
func staleResultPaths(ctx context.Context, s *store.Store, results []store.Result) ([]staleResultFile, error) {
	var stale []staleResultFile
	for _, path := range uniquePaths(results) {
		outdated, reason, err := checkStale(ctx, path, s)
		if err != nil {
			return nil, err
		}
		if !outdated {
			continue
		}
		stale = append(stale, staleResultFile{path: path, reason: reason})
	}
	return stale, nil
}

// warnStaleResults печатает в stderr по предупреждению на каждый файл
// выдачи, изменившийся после индексации. Формат json-v2 сюда не попадает:
// он несёт те же предупреждения в самом ответе, в поле warnings.
//
// Предупреждения идут в stderr, а не в stdout, чтобы не портить разбор
// вывода: json остаётся валидным, а paths - списком путей. Код выхода не
// меняется - решение о переиндексации принимает senso index, а найденный
// текст остаётся полезным и в устаревшем виде.
func warnStaleResults(ctx context.Context, s *store.Store, results []store.Result) error {
	stale, err := staleResultPaths(ctx, s, results)
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	for _, f := range stale {
		fmt.Fprintln(os.Stderr, staleWarning(shortenPath(f.path, cwd), f.reason))
	}
	return nil
}

// printSearchText печатает результаты в человекочитаемом виде: путь
// сокращается относительно текущей директории, текст обрезается окном
// сниппета вокруг слова запроса. Сниппет может быть многострочным, поэтому
// отступ ставится перед каждой его строкой.
func printSearchText(results []store.Result, query string, snippetLen int) {
	cwd, _ := os.Getwd()
	for _, r := range results {
		path := shortenPath(r.Path, cwd)
		fmt.Println(formatResultHeader(path, r.Seq, r.StartLine, r.EndLine, r.Score))
		snippet := snippetAround(r.Text, query, snippetLen)
		for _, line := range strings.Split(snippet, "\n") {
			fmt.Printf("    %s\n", line)
		}
	}
}

// searchResultJSON - структура одного результата для вывода в формате JSON.
type searchResultJSON struct {
	Path      string  `json:"path"`
	Chunk     int     `json:"chunk"`
	StartLine int     `json:"line_start"`
	EndLine   int     `json:"line_end"`
	Score     float64 `json:"score"`
	Text      string  `json:"text"`
}

// printSearchJSON печатает результаты как JSON-массив объектов.
// Пути в выводе абсолютные, текст обрезается окном сниппета вокруг слова
// запроса.
func printSearchJSON(results []store.Result, query string, snippetLen int) error {
	out := make([]searchResultJSON, 0, len(results))
	for _, r := range results {
		out = append(out, searchResultJSON{
			Path:      r.Path,
			Chunk:     r.Seq,
			StartLine: r.StartLine,
			EndLine:   r.EndLine,
			Score:     r.Score,
			Text:      snippetAround(r.Text, query, snippetLen),
		})
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

// printSearchPaths печатает уникальные абсолютные пути файлов, по одному на
// строку, в порядке первого появления в results.
func printSearchPaths(results []store.Result) {
	for _, p := range uniquePaths(results) {
		fmt.Println(p)
	}
}

// uniquePaths схлопывает результаты поиска в список уникальных путей,
// сохраняя порядок их первого появления.
func uniquePaths(results []store.Result) []string {
	seen := make(map[string]bool, len(results))
	paths := make([]string, 0, len(results))
	for _, r := range results {
		if seen[r.Path] {
			continue
		}
		seen[r.Path] = true
		paths = append(paths, r.Path)
	}
	return paths
}
