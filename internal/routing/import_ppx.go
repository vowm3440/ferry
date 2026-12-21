package routing

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	ppxMaxElements = 20000
	ppxMaxDepth    = 20
	ppxMaxText     = 64 << 10
	ppxMaxToken    = 50000
)

type ppxElement struct {
	name     string
	attrs    map[string]string
	text     strings.Builder
	children []*ppxElement
}

func parsePPX(content string) (*ppxElement, error) {
	if len(content) > MaxImportBytes || !utf8.ValidString(content) {
		return nil, errors.New("PPX 文档无效或超过 1 MiB 限制")
	}
	decoder := xml.NewDecoder(strings.NewReader(content))
	var root *ppxElement
	stack := []*ppxElement{}
	textSize, elements := 0, 0
	for tokens := 0; ; tokens++ {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil || tokens >= ppxMaxToken {
			return nil, errors.New("PPX 文档无效或超过结构限制")
		}
		if err := consumePPXToken(token, &root, &stack, &textSize, &elements, tokens); err != nil {
			return nil, err
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, errors.New("PPX 文档不完整")
	}
	return root, nil
}

func consumePPXToken(token xml.Token, root **ppxElement, stack *[]*ppxElement, textSize, elements *int, index int) error {
	switch value := token.(type) {
	case xml.Directive:
		return errors.New("PPX 不支持 DTD 或外部实体")
	case xml.ProcInst:
		if value.Target != "xml" || *root != nil || index != 0 {
			return errors.New("PPX 不支持处理指令")
		}
	case xml.StartElement:
		return startPPXElement(value, root, stack, elements)
	case xml.EndElement:
		if len(*stack) == 0 || (*stack)[len(*stack)-1].name != value.Name.Local {
			return errors.New("PPX 文档结构无效")
		}
		*stack = (*stack)[:len(*stack)-1]
	case xml.CharData:
		return appendPPXText(*stack, value, textSize)
	}
	return nil
}

func startPPXElement(token xml.StartElement, root **ppxElement, stack *[]*ppxElement, count *int) error {
	if len(*stack) >= ppxMaxDepth || token.Name.Space != "" {
		return errors.New("PPX 文档超过层级限制或含命名空间")
	}
	*count++
	if *count > ppxMaxElements {
		return errors.New("PPX 元素数量超过限制")
	}
	node, valid := newPPXElement(token)
	if !valid {
		return errors.New("PPX 属性无效或重复")
	}
	if len(*stack) == 0 {
		if *root != nil {
			return errors.New("PPX 含多个根节点")
		}
		*root = node
	} else {
		parent := (*stack)[len(*stack)-1]
		parent.children = append(parent.children, node)
	}
	*stack = append(*stack, node)
	return nil
}

func appendPPXText(stack []*ppxElement, text []byte, total *int) error {
	*total += len(text)
	if *total > ppxMaxText {
		return errors.New("PPX 文本超过限制")
	}
	if len(stack) != 0 {
		stack[len(stack)-1].text.Write(text)
		return nil
	}
	if strings.TrimSpace(string(text)) != "" {
		return errors.New("PPX 根节点之外含内容")
	}
	return nil
}

func newPPXElement(token xml.StartElement) (*ppxElement, bool) {
	if len(token.Attr) > 32 {
		return nil, false
	}
	node := &ppxElement{name: token.Name.Local, attrs: map[string]string{}}
	for _, attr := range token.Attr {
		if _, exists := node.attrs[attr.Name.Local]; exists || attr.Name.Space != "" || len(attr.Value) > 4096 {
			return nil, false
		}
		node.attrs[attr.Name.Local] = attr.Value
	}
	return node, true
}
