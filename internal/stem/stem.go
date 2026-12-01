// Package stem готовит текст для лексического (FTS5) индекса и поисковых
// запросов: токенизация как у unicode61, склейка ё/е и стемминг по Snowball
// (русский/английский, выбор языка по токену).
package stem

import (
	"strings"
	"unicode"

	"github.com/kljensen/snowball"
)

// Tokens разбивает текст на токены так же, как токенизатор unicode61 в FTS5:
// разделителем считается любой символ, не являющийся буквой или цифрой.
func Tokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// Fold приводит текст к нижнему регистру и склеивает ё с е.
func Fold(s string) string {
	s = strings.ToLower(s)
	return strings.ReplaceAll(s, "ё", "е")
}

// Text готовит текст для записи в лексический индекс: стеммирует потокенно,
// сохраняя количество и порядок токенов, чтобы фразовый поиск не ломался.
func Text(s string) string {
	tokens := Tokens(Fold(s))
	for i, t := range tokens {
		tokens[i] = stemToken(t)
	}
	return strings.Join(tokens, " ")
}

// Query превращает пользовательский запрос в выражение для FTS5 MATCH:
// чанк должен содержать все слова и фразы запроса.
func Query(s string) string {
	return strings.Join(queryParts(s), " AND ")
}

// QueryAny - смягчённый вариант Query: чанку достаточно содержать хотя бы
// одно слово или фразу запроса. Для запроса из одной части (или пустого)
// возвращает пустую строку: смягчать в нём нечего.
func QueryAny(s string) string {
	parts := queryParts(s)
	if len(parts) < 2 {
		return ""
	}
	return strings.Join(parts, " OR ")
}

// stopWords - служебные слова русского и английского: предлоги, союзы,
// частицы, артикли и вопросительные слова. В запросе они ничего не говорят
// о теме, но при строгом "И" отсекают чанк, в котором нужное сказано без
// них. Слова уже приведены через Fold.
var stopWords = func() map[string]bool {
	const list = `
		а без бы в во где для до же за зачем и из или как когда ко к ли
		на над не но о об от по под почему при про с со то у что
		a an and are at be by do does for from how in is of on or the
		to was what when where which why with`
	m := make(map[string]bool)
	for _, w := range strings.Fields(list) {
		m[w] = true
	}
	return m
}()

// StopWord сообщает, служебное ли это слово (см. stopWords). Слово
// ожидается уже приведённым через Fold.
func StopWord(w string) bool {
	return stopWords[w]
}

// queryParts разбирает запрос на части выражения MATCH: слова вне кавычек
// и фразы в кавычках.
//
// Служебные слова вне кавычек в выражение не попадают: "оплата при
// доставке" ищется как "оплата доставке". Во фразе они остаются на месте,
// а запрос из одних служебных слов ищется как есть - так слово вроде "for"
// по-прежнему можно найти.
func queryParts(s string) []string {
	var parts, stops []string
	rest := Fold(s)

	plain := func(s string) {
		p, st := plainPart(s)
		parts = append(parts, p...)
		stops = append(stops, st...)
	}

	for {
		open := strings.IndexByte(rest, '"')
		if open == -1 {
			plain(rest)
			break
		}

		plain(rest[:open])
		rest = rest[open+1:]

		close := strings.IndexByte(rest, '"')
		if close == -1 {
			// Непарная кавычка: остаток трактуем как обычные токены.
			plain(rest)
			break
		}

		if phrase := phrasePart(rest[:close]); phrase != "" {
			parts = append(parts, phrase)
		}
		rest = rest[close+1:]
	}

	if len(parts) == 0 {
		return stops
	}
	return parts
}

// plainPart разбивает текст вне кавычек на слова, каждое оборачивая в свои
// кавычки, и возвращает отдельно обычные слова и служебные (см. stopWords).
// Слово с завершающим "*" не стеммируется — это префиксный поиск, "*"
// выносится за пределы кавычек.
//
// Tokens() тут не подходит: для неё "*" тоже разделитель, а он должен
// остаться приклеенным к слову как маркер префикса.
func plainPart(s string) (parts, stops []string) {
	for _, field := range strings.Fields(s) {
		words := wordsWithStar(field)
		if c := compoundPart(words); c != "" {
			parts = append(parts, c)
			continue
		}
		for _, w := range words {
			switch {
			case strings.HasSuffix(w, "*"):
				parts = append(parts, `"`+strings.TrimSuffix(w, "*")+`"*`)
			case StopWord(w):
				stops = append(stops, `"`+stemToken(w)+`"`)
			default:
				parts = append(parts, `"`+stemToken(w)+`"`)
			}
		}
	}
	return parts, stops
}

// compoundPart строит часть выражения для составного слова - нескольких
// слов, написанных без пробела через знаки: "tasks.task.list",
// "client_max_body_size", "docs/usage.md". Чанк по-прежнему обязан
// содержать все его слова, но вариант, где они стоят подряд, добавлен
// отдельной фразой: у фразы свой вес в bm25, и точное вхождение
// идентификатора встаёт выше чанков, где те же слова разбросаны по тексту.
//
// Возвращает пустую строку, если слово одно или в нём есть префикс со
// звёздочкой: такие слова разбираются по отдельности.
func compoundPart(words []string) string {
	if len(words) < 2 {
		return ""
	}
	stems := make([]string, len(words))
	for i, w := range words {
		if strings.HasSuffix(w, "*") {
			return ""
		}
		stems[i] = stemToken(w)
	}
	return `("` + strings.Join(stems, " ") + `" OR ("` + strings.Join(stems, `" AND "`) + `"))`
}

// wordsWithStar разбивает строку так же, как Tokens (разделитель — не буква
// и не цифра), но сохраняет завершающий "*" в составе слова.
func wordsWithStar(s string) []string {
	var out []string
	var buf []rune
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			buf = append(buf, r)
		case r == '*' && len(buf) > 0:
			buf = append(buf, r)
			out = append(out, string(buf))
			buf = nil
		default:
			if len(buf) > 0 {
				out = append(out, string(buf))
				buf = nil
			}
		}
	}
	if len(buf) > 0 {
		out = append(out, string(buf))
	}
	return out
}

// phrasePart стеммирует токены фразы и склеивает их в одну кавычную группу.
func phrasePart(s string) string {
	tokens := Tokens(s)
	if len(tokens) == 0 {
		return ""
	}
	for i, t := range tokens {
		tokens[i] = stemToken(t)
	}
	return `"` + strings.Join(tokens, " ") + `"`
}

// stemToken стеммирует один токен, выбирая язык по наличию кириллицы: если
// хотя бы одна руна кириллическая — "russian", иначе "english". Ошибку
// стеммера игнорируем, возвращая токен без изменений.
func stemToken(t string) string {
	lang := "english"
	for _, r := range t {
		if unicode.Is(unicode.Cyrillic, r) {
			lang = "russian"
			break
		}
	}
	stemmed, err := snowball.Stem(t, lang, true)
	if err != nil {
		return t
	}
	return stemmed
}

// Stem стеммирует один токен и возвращает его основу. Токен ожидается уже
// приведённым через Fold. Экспортированная обёртка над stemToken нужна тем,
// кто ищет совпадение словоформ вне индекса, - например, чтобы подсветить
// или центрировать сниппет на слове запроса в исходном тексте чанка.
func Stem(t string) string {
	return stemToken(t)
}
