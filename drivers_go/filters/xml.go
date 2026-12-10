package filters

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"datahumper/drivers_go/driverlib"
)

type xmlElement struct {
	name     xml.Name
	attrs    []xml.Attr
	start    int
	raw      []byte
	children []xmlPart
}

type xmlPart struct {
	name    string
	text    []byte
	element *xmlElement
}

const latin1XMLKey = "\x00datatree:xml:latin1:"
const latin1XMLDriver = "xml_latin1_fragment_driver"

// A nested element retains its source bytes but omits the document's encoding declaration.
func ChildDriver(driver, key string) string {
	if driver == "xml_driver" && strings.HasPrefix(key, latin1XMLKey) {
		return latin1XMLDriver
	}
	return driver
}

func listXML(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	return listEncodedXML(raw, false)
}

func listLatin1XMLFragment(raw []byte) ([]driverlib.Resource, map[string][]byte, error) {
	return listEncodedXML(raw, true)
}

func listEncodedXML(raw []byte, latin1Fragment bool) ([]driverlib.Resource, map[string][]byte, error) {
	input, err := readXMLInput(raw, latin1Fragment)
	if err != nil {
		return nil, nil, err
	}
	decoder := xml.NewDecoder(bytes.NewReader(input.text))
	decoder.CharsetReader = func(label string, rest io.Reader) (io.Reader, error) {
		return input.declaredCharset(strings.ToLower(label), rest, int(decoder.InputOffset()))
	}
	var root *xmlElement
	var stack []*xmlElement
	for {
		start := input.sourcePosition(int(decoder.InputOffset()))
		token, err := decoder.Token()
		switch {
		case err == io.EOF:
			return xmlChildren(root, input.latin1)
		case err != nil:
			return nil, nil, fmt.Errorf("cannot parse XML at byte %d: %v", start, err)
		default:
		}
		switch value := token.(type) {
		case xml.StartElement:
			node := &xmlElement{name: value.Name, attrs: value.Attr, start: start}
			switch {
			case len(stack) > 128:
				return nil, nil, fmt.Errorf("cannot browse XML: nesting exceeds 128 levels")
			case len(stack) == 0 && root != nil:
				return nil, nil, fmt.Errorf("cannot parse XML: expected one root element, found another at byte %d", start)
			case len(stack) == 0:
				root = node
			default:
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, xmlPart{element: node})
			}
			stack = append(stack, node)
		case xml.EndElement:
			node := stack[len(stack)-1]
			node.raw = raw[node.start:input.sourcePosition(int(decoder.InputOffset()))]
			stack = stack[:len(stack)-1]
		case xml.CharData:
			switch {
			case len(stack) == 0 && len(bytes.TrimSpace(value)) != 0:
				return nil, nil, fmt.Errorf("cannot parse XML: non-whitespace outside the root element at byte %d", start)
			case len(stack) != 0:
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, xmlPart{name: "[text]", text: bytes.Clone(value)})
			default:
			}
		case xml.Comment:
			switch len(stack) {
			case 0:
			default:
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, xmlPart{name: "[comment]", text: bytes.Clone(value)})
			}
		default:
			// Processing instructions and declarations are retained in source bytes.
		}
	}
}

type xmlInput struct {
	text         []byte
	order        binary.ByteOrder
	utf8BOM      bool
	latin1       bool
	textPosition int
	sourceOffset int
}

func readXMLInput(raw []byte, latin1Fragment bool) (xmlInput, error) {
	input := xmlInput{text: raw}
	switch {
	case latin1Fragment:
		input.decodeLatin1(0)
	case bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}):
		input.text, input.utf8BOM, input.sourceOffset = raw[3:], true, 3
	default:
		input.order, input.sourceOffset = driverlib.XMLUTF16Order(raw)
	}
	if input.order == nil {
		return input, nil
	}
	var text bytes.Buffer
	for offset := input.sourceOffset; offset < len(raw); offset += 2 {
		if len(raw)-offset < 2 {
			return input, fmt.Errorf("cannot decode UTF-16 XML: incomplete code unit at byte %d", offset)
		}
		value := rune(input.order.Uint16(raw[offset:]))
		if utf16.IsSurrogate(value) {
			if len(raw)-offset < 4 {
				return input, fmt.Errorf("cannot decode UTF-16 XML: incomplete surrogate pair at byte %d", offset)
			}
			value = utf16.DecodeRune(value, rune(input.order.Uint16(raw[offset+2:])))
			if value == utf8.RuneError {
				return input, fmt.Errorf("cannot decode UTF-16 XML: invalid surrogate pair at byte %d", offset)
			}
			offset += 2
		}
		text.WriteRune(value)
	}
	input.text = text.Bytes()
	return input, nil
}

func (input *xmlInput) declaredCharset(label string, rest io.Reader, offset int) (io.Reader, error) {
	if input.textPosition != 0 || input.latin1 {
		return nil, fmt.Errorf("unexpected XML encoding declaration %q after the document start", label)
	}
	switch {
	case input.order != nil && (label == "utf-16" ||
		(label == "utf-16le" && input.order == binary.LittleEndian) ||
		(label == "utf-16be" && input.order == binary.BigEndian)):
		return rest, nil
	case (label == "iso-8859-1" || label == "latin1") && input.order == nil && !input.utf8BOM:
		input.decodeLatin1(offset)
		return bytes.NewReader(input.text[offset:]), nil
	default:
		return nil, fmt.Errorf("XML encoding %q is unsupported or conflicts with the source byte order", label)
	}
}

func (input *xmlInput) decodeLatin1(offset int) {
	var text bytes.Buffer
	text.Write(input.text[:offset])
	for _, value := range input.text[offset:] {
		text.WriteRune(rune(value))
	}
	input.text, input.latin1 = text.Bytes(), true
}

// Decoder offsets count UTF-8 bytes. Advance both cursors together so children
// retain their original encoding and lexical bytes without an offset table.
func (input *xmlInput) sourcePosition(end int) int {
	part := input.text[input.textPosition:end]
	switch {
	case input.order != nil:
		for len(part) > 0 {
			value, size := utf8.DecodeRune(part)
			input.sourceOffset += 2 * utf16.RuneLen(value)
			part = part[size:]
		}
	case input.latin1:
		input.sourceOffset += utf8.RuneCount(part)
	default:
		input.sourceOffset += len(part)
	}
	input.textPosition = end
	return input.sourceOffset
}

func xmlChildren(root *xmlElement, latin1 bool) ([]driverlib.Resource, map[string][]byte, error) {
	switch root {
	case nil:
		return nil, nil, fmt.Errorf("cannot browse XML: expected a root element")
	default:
	}
	resources := []driverlib.Resource{driverlib.KV("element", xmlName(root.name))}
	children := map[string][]byte{}
	for _, attribute := range root.attrs {
		resources = appendChild(resources, children, "@"+xmlName(attribute.Name), "text", []byte(attribute.Value))
	}
	for _, part := range root.children {
		switch part.element {
		case nil:
			resources = appendChild(resources, children, part.name, "text", part.text)
		default:
			key := fmt.Sprintf("item-%d", len(resources))
			if latin1 {
				key = latin1XMLKey + key
			}
			children[key] = part.element.raw
			resources = append(resources, driverlib.Resource{Name: xmlName(part.element.name), Kind: "xml", Key: key, Size: int64(len(part.element.raw))})
		}
	}
	return resources, children, nil
}

func xmlName(name xml.Name) string {
	switch name.Space {
	case "":
		return name.Local
	default:
		return "{" + name.Space + "}" + name.Local
	}
}
