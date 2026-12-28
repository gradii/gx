package compiler

// StyleTokenKind classifies lexical tokens inside a `<style>...</style>` block.
// StyleTokenizer is completely decoupled from TemplateTokenizer and stateless.
type StyleTokenKind uint8

const (
	StyleTokEOF StyleTokenKind = iota
	StyleTokIllegal
	StyleTokComment     // `// ...` or `/* ... */`
	StyleTokNewline     // `\n`
	StyleTokLBrace      // `{`
	StyleTokRBrace      // `}`
	StyleTokColon       // `:`
	StyleTokSemi        // `;`
	StyleTokAmp         // `&`
	StyleTokDot         // bare `.` not followed by an identifier or digit
	StyleTokClass       // `.className`
	StyleTokIdent       // `padding`, `nine-slice-tint`, `tile-fit`, `hover`, `true`
	StyleTokDesignToken // `$surface.card`, `$danger`
	StyleTokHexColor    // `#RGB`, `#RGBA`, `#RRGGBB`, `#RRGGBBAA`
	StyleTokString      // `"..."` or `` `...` ``
	StyleTokNumber      // `12`, `-2`, `0.5`
)

// StyleToken is one lexical token inside `<style>` with absolute .gx file byte offsets.
type StyleToken struct {
	Kind  StyleTokenKind
	Flags TokenFlags
	Span  Span
}

// TokenizeStyle lexes the `<style>` interior range `src[bodySpan.Start:bodySpan.End]`
// into a flat token slice whose Span offsets are absolute byte indices in `src`.
// It never panics or aborts on malformed input.
func TokenizeStyle(src []byte, bodySpan Span) []StyleToken {
	start := max(0, min(bodySpan.Start, len(src)))
	limit := max(start, min(bodySpan.End, len(src)))

	capGuess := (limit-start)/4 + 4
	toks := make([]StyleToken, 0, capGuess)
	var pendingFlags TokenFlags

	emit := func(kind StyleTokenKind, extraFlags TokenFlags, s, e int) {
		toks = append(toks, StyleToken{
			Kind:  kind,
			Flags: pendingFlags | extraFlags,
			Span:  Span{Start: s, End: e},
		})
		if kind != StyleTokComment && kind != StyleTokNewline {
			pendingFlags = 0
		}
	}

	i := start
	for i < limit {
		ch := src[i]

		// Horizontal whitespace
		if ch == ' ' || ch == '\t' || ch == '\r' {
			i++
			continue
		}
		if ch == '\n' {
			toks = append(toks, StyleToken{
				Kind:  StyleTokNewline,
				Flags: pendingFlags,
				Span:  Span{Start: i, End: i + 1},
			})
			pendingFlags |= TokenFlagNewlineBefore
			i++
			continue
		}

		// Comments (`//` and `/* */`), recognized ONLY outside strings
		if ch == '/' && i+1 < limit {
			if src[i+1] == '/' {
				end := scanLineCommentBytes(src, i, limit)
				emit(StyleTokComment, 0, i, end)
				i = end
				continue
			}
			if src[i+1] == '*' {
				end, ok := scanBlockCommentBytes(src, i, limit)
				var fl TokenFlags
				if !ok {
					fl = TokenFlagUnterminated
				}
				emit(StyleTokComment, fl, i, end)
				for k := i; k < end; k++ {
					if src[k] == '\n' {
						pendingFlags |= TokenFlagNewlineBefore
						break
					}
				}
				i = end
				continue
			}
		}

		// Quoted string literals (`"..."` or `` `...` ``)
		if ch == '"' || ch == '`' {
			end, ok := scanQuotedBytes(src, i, limit, false)
			var fl TokenFlags
			if !ok {
				fl = TokenFlagUnterminated
			}
			emit(StyleTokString, fl, i, end)
			i = end
			continue
		}

		// Punctuation
		switch ch {
		case '{':
			emit(StyleTokLBrace, 0, i, i+1)
			i++
			continue
		case '}':
			emit(StyleTokRBrace, 0, i, i+1)
			i++
			continue
		case ':':
			emit(StyleTokColon, 0, i, i+1)
			i++
			continue
		case ';':
			emit(StyleTokSemi, 0, i, i+1)
			i++
			continue
		case '&':
			emit(StyleTokAmp, 0, i, i+1)
			i++
			continue
		}

		// `.className`, `.5` float, or bare `.`
		if ch == '.' {
			if i+1 < limit && isStyleIdentStart(src[i+1]) {
				j := i + 2
				for j < limit && isStyleIdentPart(src[j]) {
					j++
				}
				emit(StyleTokClass, 0, i, j)
				i = j
				continue
			}
			if i+1 < limit && isDigitByte(src[i+1]) {
				j := scanStyleNumberTail(src, i, limit)
				emit(StyleTokNumber, 0, i, j)
				i = j
				continue
			}
			emit(StyleTokDot, 0, i, i+1)
			i++
			continue
		}

		// `$design.token`
		if ch == '$' {
			j := i + 1
			for j < limit && (isStyleIdentPart(src[j]) || src[j] == '.') {
				j++
			}
			emit(StyleTokDesignToken, 0, i, j)
			i = j
			continue
		}

		// `#RGB`, `#RGBA`, `#RRGGBB`, `#RRGGBBAA`
		if ch == '#' {
			j := i + 1
			for j < limit && isStyleIdentPart(src[j]) {
				j++
			}
			emit(StyleTokHexColor, 0, i, j)
			i = j
			continue
		}

		// Numeric literal (`12`, `-2`, `0.5`, `-0.5`)
		if isDigitByte(ch) || (ch == '-' && i+1 < limit && (isDigitByte(src[i+1]) || (src[i+1] == '.' && i+2 < limit && isDigitByte(src[i+2])))) {
			j := scanStyleNumberTail(src, i, limit)
			emit(StyleTokNumber, 0, i, j)
			i = j
			continue
		}

		// Identifier / property key / keyword (`padding`, `nine-slice-tint`, `tile-fit`)
		if isStyleIdentStart(ch) {
			j := i + 1
			for j < limit && isStyleIdentPart(src[j]) {
				j++
			}
			emit(StyleTokIdent, 0, i, j)
			i = j
			continue
		}

		emit(StyleTokIllegal, 0, i, i+1)
		i++
	}

	toks = append(toks, StyleToken{
		Kind:  StyleTokEOF,
		Flags: pendingFlags,
		Span:  Span{Start: limit, End: limit},
	})
	return toks
}

func isDigitByte(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func isStyleIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '-'
}

func isStyleIdentPart(ch byte) bool {
	return isStyleIdentStart(ch) || isDigitByte(ch)
}

func scanStyleNumberTail(src []byte, start, limit int) int {
	j := start
	if j < limit && src[j] == '-' {
		j++
	}
	for j < limit && isDigitByte(src[j]) {
		j++
	}
	if j < limit && src[j] == '.' && j+1 < limit && isDigitByte(src[j+1]) {
		j += 2
		for j < limit && isDigitByte(src[j]) {
			j++
		}
	}
	// Keep any immediately attached unit suffix (e.g. `12px`) glued to the token
	// so invalid unit suffixes are rejected as one token rather than split into 2 fields.
	for j < limit && (isStyleIdentPart(src[j]) || src[j] == '%') {
		j++
	}
	return j
}
