package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxPDFExtractBytes = 128 * 1024
)

var (
	pdfVersionRe = regexp.MustCompile(`%PDF-(\d+\.\d+)`)
	pdfPageRe    = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfURIRe     = regexp.MustCompile(`/URI\s*\(\s*(https?://[^)\s]+)`)
	pdfTitleRe   = regexp.MustCompile(`/Title\s*\(([^)]{1,200})\)`)
	pdfAuthorRe  = regexp.MustCompile(`/Author\s*\(([^)]{1,200})\)`)
	pdfSubjectRe = regexp.MustCompile(`/Subject\s*\(([^)]{1,200})\)`)
)

func isRTFFile(name string, kind string, data []byte) bool {
	lowerName := strings.ToLower(name)
	lowerKind := strings.ToLower(kind)
	if strings.HasSuffix(lowerName, ".rtf") || strings.Contains(lowerKind, "rtf") {
		return true
	} else if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{\\rtf")) {
		return true
	} else {
		return false
	}
}

func isPDFFile(name string, kind string, data []byte) bool {
	lowerName := strings.ToLower(name)
	lowerKind := strings.ToLower(kind)
	if strings.HasSuffix(lowerName, ".pdf") || strings.Contains(lowerKind, "pdf") {
		return true
	} else {
		head := data
		if len(head) > 1024 {
			head = head[:1024]
		} else {
			// within header window
		}
		return bytes.Contains(head, []byte("%PDF-"))
	}
}

func isRTFSkippedGroup(word string) bool {
	switch word {
	case "fonttbl", "colortbl", "stylesheet", "info", "pict", "object", "header", "footer",
		"headerl", "headerr", "headerf", "footerl", "footerr", "footerf",
		"listtable", "listoverridetable", "revtbl", "rsidtbl", "generator", "themedata",
		"colorschememapping", "datastore", "xmlnstbl", "latentstyles", "mmathPr", "fldinst":
		return true
	default:
		return false
	}
}

func decodeWin1252Byte(b byte) rune {
	switch b {
	case 0x80:
		return '€'
	case 0x85:
		return '…'
	case 0x91:
		return '‘'
	case 0x92:
		return '’'
	case 0x93:
		return '“'
	case 0x94:
		return '”'
	case 0x95:
		return '•'
	case 0x96:
		return '–'
	case 0x97:
		return '—'
	default:
		return rune(b)
	}
}

func parseRTFControlWord(data []byte, pos int) (string, int, bool, int) {
	n := len(data)
	start := pos
	for pos < n && ((data[pos] >= 'a' && data[pos] <= 'z') || (data[pos] >= 'A' && data[pos] <= 'Z')) {
		pos++
	}
	word := string(data[start:pos])
	hasParam := false
	param := 0
	sign := 1
	if pos < n && data[pos] == '-' {
		sign = -1
		pos++
	} else {
		// positive or no param
	}
	paramStart := pos
	for pos < n && data[pos] >= '0' && data[pos] <= '9' {
		param = param*10 + int(data[pos]-'0')
		pos++
	}
	if pos > paramStart {
		hasParam = true
		param = param * sign
	} else {
		// no numeric parameter
	}
	if pos < n && data[pos] == ' ' {
		pos++
	} else {
		// no delimiter space
	}
	return word, param, hasParam, pos
}

func formatRTFPreview(data []byte) string {
	var out strings.Builder
	skipStack := make([]bool, 0, 16)
	skipping := false
	ucSkip := 1
	pendingSkipChars := 0
	i := 0
	n := len(data)

	for i < n {
		ch := data[i]
		if ch == '{' {
			skipStack = append(skipStack, skipping)
			i++
		} else if ch == '}' {
			if len(skipStack) > 0 {
				skipping = skipStack[len(skipStack)-1]
				skipStack = skipStack[:len(skipStack)-1]
			} else {
				skipping = false
			}
			i++
		} else if ch == '\r' || ch == '\n' {
			i++
		} else if ch == '\\' && i+1 < n {
			next := data[i+1]
			if next == '\\' || next == '{' || next == '}' {
				if !skipping {
					out.WriteByte(next)
				} else {
					// inside skipped group
				}
				i += 2
			} else if next == '*' {
				skipping = true
				i += 2
			} else if next == '~' {
				if !skipping {
					out.WriteByte(' ')
				} else {
					// skipped
				}
				i += 2
			} else if next == '_' {
				if !skipping {
					out.WriteByte('-')
				} else {
					// skipped
				}
				i += 2
			} else if next == '\'' && i+3 < n {
				hexVal, err := strconv.ParseUint(string(data[i+2:i+4]), 16, 8)
				if err == nil && !skipping {
					if pendingSkipChars > 0 {
						pendingSkipChars--
					} else {
						out.WriteRune(decodeWin1252Byte(byte(hexVal)))
					}
				} else {
					// invalid hex or skipped
				}
				i += 4
			} else if next == '\r' || next == '\n' {
				if !skipping {
					out.WriteByte('\n')
				} else {
					// skipped
				}
				i += 2
			} else {
				word, param, hasParam, nextPos := parseRTFControlWord(data, i+1)
				i = nextPos
				if isRTFSkippedGroup(word) {
					skipping = true
				} else if word == "uc" && hasParam && param >= 0 {
					ucSkip = param
				} else if !skipping {
					if word == "par" || word == "line" {
						out.WriteByte('\n')
					} else if word == "tab" {
						out.WriteString("    ")
					} else if word == "u" && hasParam {
						code := param
						if code < 0 {
							code += 65536
						} else {
							// non-negative codepoint
						}
						out.WriteRune(rune(code))
						pendingSkipChars = ucSkip
					} else if word == "emdash" {
						out.WriteRune('—')
					} else if word == "endash" {
						out.WriteRune('–')
					} else if word == "lquote" {
						out.WriteRune('‘')
					} else if word == "rquote" {
						out.WriteRune('’')
					} else if word == "ldblquote" {
						out.WriteRune('“')
					} else if word == "rdblquote" {
						out.WriteRune('”')
					} else if word == "bullet" {
						out.WriteRune('•')
					} else {
						// ignore formatting control word
					}
				} else {
					// inside skipped group
				}
			}
		} else {
			if !skipping {
				if pendingSkipChars > 0 {
					pendingSkipChars--
				} else {
					out.WriteByte(ch)
				}
			} else {
				// inside skipped group
			}
			i++
		}
	}

	cleaned := strings.TrimSpace(out.String())
	if cleaned == "" {
		return "(RTF document contains no extractable text; press 'o' to open in external viewer)"
	} else {
		return collapseExcessBlankLines(cleaned)
	}
}

func collapseExcessBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blanks := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == "" {
			blanks++
			if blanks <= 1 {
				out = append(out, "")
			} else {
				// collapse extra blank line
			}
		} else {
			blanks = 0
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, "\n")
}

func tryPdftotext(data []byte) (string, bool) {
	binPath, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", false
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binPath, "-layout", "-", "-")
		cmd.Stdin = bytes.NewReader(data)
		out, runErr := cmd.Output()
		if runErr != nil {
			return "", false
		} else {
			trimmed := strings.TrimSpace(string(out))
			if trimmed == "" {
				return "", false
			} else {
				return trimmed, true
			}
		}
	}
}

func decodePDFStringLiteral(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		var sb strings.Builder
		for i := 2; i+1 < len(raw); i += 2 {
			r := rune(uint16(raw[i])<<8 | uint16(raw[i+1]))
			if r >= 32 || r == '\n' || r == '\t' {
				sb.WriteRune(r)
			} else {
				// skip control rune
			}
		}
		return sb.String()
	} else {
		var sb strings.Builder
		i := 0
		for i < len(raw) {
			if raw[i] == '\\' && i+1 < len(raw) {
				next := raw[i+1]
				switch next {
				case 'n':
					sb.WriteByte('\n')
					i += 2
				case 'r':
					sb.WriteByte('\n')
					i += 2
				case 't':
					sb.WriteByte('\t')
					i += 2
				case '(', ')', '\\':
					sb.WriteByte(next)
					i += 2
				default:
					if next >= '0' && next <= '7' {
						octEnd := i + 2
						for octEnd < len(raw) && octEnd < i+4 && raw[octEnd] >= '0' && raw[octEnd] <= '7' {
							octEnd++
						}
						val, err := strconv.ParseUint(string(raw[i+1:octEnd]), 8, 8)
						if err == nil && val >= 32 {
							sb.WriteRune(decodeWin1252Byte(byte(val)))
						} else {
							// non-printable octal
						}
						i = octEnd
					} else {
						i += 2
					}
				}
			} else {
				if raw[i] >= 32 && raw[i] != 127 {
					sb.WriteRune(decodeWin1252Byte(raw[i]))
				} else if raw[i] == '\n' || raw[i] == '\t' {
					sb.WriteByte(raw[i])
				} else {
					// ignore binary byte
				}
				i++
			}
		}
		return sb.String()
	}
}

func extractTextFromPDFContentStream(stream []byte, out *strings.Builder) {
	n := len(stream)
	i := 0
	inText := false
	for i < n && out.Len() < maxPDFExtractBytes {
		if !inText {
			idx := bytes.Index(stream[i:], []byte("BT"))
			if idx < 0 {
				return
			} else {
				i += idx + 2
				inText = true
			}
		} else if stream[i] == '(' {
			i++
			start := i
			depth := 1
			for i < n && depth > 0 {
				if stream[i] == '\\' && i+1 < n {
					i += 2
				} else if stream[i] == '(' {
					depth++
					i++
				} else if stream[i] == ')' {
					depth--
					if depth > 0 {
						i++
					} else {
						// matched closing paren
					}
				} else {
					i++
				}
			}
			decoded := decodePDFStringLiteral(stream[start:i])
			if decoded != "" {
				out.WriteString(decoded)
			} else {
				// empty literal
			}
			if i < n && stream[i] == ')' {
				i++
			} else {
				// end of stream
			}
		} else if i+1 < n && stream[i] == 'E' && stream[i+1] == 'T' {
			inText = false
			out.WriteByte('\n')
			i += 2
		} else if i+1 < n && stream[i] == 'T' && (stream[i+1] == '*' || stream[i+1] == 'd' || stream[i+1] == 'D') {
			out.WriteByte('\n')
			i += 2
		} else {
			i++
		}
	}
}

func extractPDFText(data []byte) string {
	var out strings.Builder
	pos := 0
	n := len(data)
	for pos < n && out.Len() < maxPDFExtractBytes {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		} else {
			sStart := pos + idx + len("stream")
			if sStart < n && data[sStart] == '\r' {
				sStart++
			} else {
				// no CR
			}
			if sStart < n && data[sStart] == '\n' {
				sStart++
			} else {
				// no LF
			}
			eIdx := bytes.Index(data[sStart:], []byte("endstream"))
			if eIdx < 0 {
				break
			} else {
				chunk := data[sStart : sStart+eIdx]
				pos = sStart + eIdx + len("endstream")
				zr, zErr := zlib.NewReader(bytes.NewReader(chunk))
				if zErr == nil {
					inflated, readErr := io.ReadAll(io.LimitReader(zr, 2*1024*1024))
					_ = zr.Close()
					if readErr == nil && len(inflated) > 0 {
						extractTextFromPDFContentStream(inflated, &out)
					} else {
						// inflate read failed
					}
				} else {
					extractTextFromPDFContentStream(chunk, &out)
				}
			}
		}
	}
	return collapseExcessBlankLines(strings.TrimSpace(out.String()))
}

func formatPDFPreview(data []byte) string {
	var sb strings.Builder
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	} else {
		// full buffer fits
	}
	version := "unknown"
	if m := pdfVersionRe.FindSubmatch(head); m != nil {
		version = string(m[1])
	} else {
		// unknown version
	}
	pages := len(pdfPageRe.FindAll(data, -1))
	if pages > 0 {
		sb.WriteString(fmt.Sprintf("PDF %s  |  Pages: %d  |  Size: %s  [o: open viewer]\n", version, pages, strings.TrimSpace(formatHumanSize(int64(len(data))))))
	} else {
		sb.WriteString(fmt.Sprintf("PDF %s  |  Size: %s  [o: open viewer]\n", version, strings.TrimSpace(formatHumanSize(int64(len(data))))))
	}

	if m := pdfTitleRe.FindSubmatch(data); m != nil {
		sb.WriteString("Title:   " + decodePDFStringLiteral(m[1]) + "\n")
	} else {
		// no title
	}
	if m := pdfAuthorRe.FindSubmatch(data); m != nil {
		sb.WriteString("Author:  " + decodePDFStringLiteral(m[1]) + "\n")
	} else {
		// no author
	}
	if m := pdfSubjectRe.FindSubmatch(data); m != nil {
		sb.WriteString("Subject: " + decodePDFStringLiteral(m[1]) + "\n")
	} else {
		// no subject
	}

	sb.WriteString("────────────────────────────────────────\n")

	extracted, ok := tryPdftotext(data)
	if !ok {
		extracted = extractPDFText(data)
	} else {
		// pdftotext succeeded
	}

	if extracted != "" {
		sb.WriteString(extracted)
		sb.WriteByte('\n')
	} else {
		sb.WriteString("(No extractable text found — PDF may be scanned/image-only or use custom font encoding.)\nPress 'o' to open in your system PDF viewer.\n")
	}

	uris := pdfURIRe.FindAllSubmatch(data, 20)
	if len(uris) > 0 {
		sb.WriteString("\nLinks:\n")
		seen := make(map[string]bool)
		for _, u := range uris {
			link := string(u[1])
			if !seen[link] {
				seen[link] = true
				sb.WriteString("  • " + link + "\n")
			} else {
				// duplicate link
			}
		}
	} else {
		// no links
	}
	return sb.String()
}

func formatDirectoryPreview(name string, resources []Resource) string {
	var sb strings.Builder
	dirCount := 0
	fileCount := 0
	var totalBytes int64 = 0
	for _, r := range resources {
		if r.Kind == "directory" {
			dirCount++
		} else {
			fileCount++
		}
		if r.Size > 0 {
			totalBytes += r.Size
		} else {
			// skip non-positive size
		}
	}

	sb.WriteString(fmt.Sprintf("%sDirectory: %s%s\n", ansiFgBrightCyan+ansiBold, name, ansiReset))
	sb.WriteString(fmt.Sprintf("Items: %d (%d dirs, %d files)  Total: %s\n", len(resources), dirCount, fileCount, strings.TrimSpace(formatHumanSize(totalBytes))))
	sb.WriteString(ansiFgBrightBlack + "────────────────────────────────────────" + ansiReset + "\n")

	if len(resources) == 0 {
		sb.WriteString("(empty directory)\n")
		return sb.String()
	} else {
		for _, r := range resources {
			if r.Kind == "error" {
				sb.WriteString("[ERR] " + strings.ReplaceAll(messageText(r.Name), "\n", "\n[ERR] ") + "\n")
				continue
			}
			badge, badgeColor := getKindBadge(r.Kind)
			displayName := r.Name
			if r.Kind == "directory" {
				displayName += "/"
			} else {
				// keep file name
			}
			sizeStr := formatHumanSize(r.Size)
			if r.Kind == "directory" && r.Size <= 0 {
				sizeStr = "      -"
			} else {
				// keep formatted size
			}
			sb.WriteString(fmt.Sprintf("%s%s%s %-26s %s%s%s\n", badgeColor, badge, ansiReset, displayName, ansiFgBrightBlack, sizeStr, ansiReset))
		}
		return sb.String()
	}
}
