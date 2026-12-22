package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const continueAPIBase = baseURL
const continueProvider = "openai"
const continueModelPrefix = "Raytone - "

var (
	continueErrInput      = issue("配置编码异常，已保留", "The file encoding is invalid. The file was left unchanged.")
	continueErrJSONModels = issue("models 应为数组，已保留", "The models field must be an array. The file was left unchanged.")
	continueErrYAML       = issue("YAML 格式不支持，已保留", "The YAML format is unsupported. The file was left unchanged.")
	continueErrYAMLShape  = issue("无法安全合并 YAML，已保留", "Could not safely merge YAML. The file was left unchanged.")
	continueErrYAMLInline = issue("暂不支持此 models 格式，已保留", "This models format is unsupported. The file was left unchanged.")
	continueErrModels     = issue("没有可用模型", "No models available")
)

func mergeContinue(original []byte, isJSON bool, models []string, key string) ([]byte, error) {
	if len(models) == 0 {
		return nil, continueErrModels
	}
	if !utf8.Valid(original) {
		return nil, continueErrInput
	}
	if isJSON {
		return continueMergeJSON(original, models, key)
	}
	return continueMergeYAML(original, models, key)
}

func continueOwned(item object) bool {
	model, ok := item["model"].(string)
	if !ok || model == "" || item["provider"] != continueProvider || !sameURL(item["apiBase"], continueAPIBase) {
		return false
	}
	marker := false
	for _, k := range []string{"title", "name"} {
		if v, exists := item[k]; exists {
			if v != continueModelPrefix+model {
				return false
			}
			marker = true
		}
	}
	return marker
}

func continueMergeJSON(original []byte, models []string, key string) ([]byte, error) {
	root, err := parseObject(original)
	if err != nil {
		return nil, err
	}
	var next []any
	if raw, exists := root["models"]; exists {
		items, ok := raw.([]any)
		if !ok {
			return nil, continueErrJSONModels
		}
		for _, item := range items {
			fields, _ := item.(object)
			if !continueOwned(fields) {
				next = append(next, item)
			}
		}
	}
	for _, id := range models {
		next = append(next, object{"title": continueModelPrefix + id, "model": id, "apiBase": continueAPIBase, "apiKey": key, "provider": continueProvider})
	}
	root["models"] = next
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func continueYAMLQuote(value string) string {
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			return strconv.Quote(value)
		}
	}
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func continueYAMLItemLines(models []string, key string, indent string) []string {
	lines := make([]string, 0, len(models)*5)
	for _, model := range models {
		lines = append(lines,
			indent+"- name: "+continueYAMLQuote(continueModelPrefix+model),
			indent+"  provider: "+continueProvider,
			indent+"  model: "+continueYAMLQuote(model),
			indent+"  apiBase: "+continueYAMLQuote(continueAPIBase),
			indent+"  apiKey: "+continueYAMLQuote(key),
		)
	}
	return lines
}

func continueYAMLDocEnd(line string) bool {
	if !strings.HasPrefix(line, "...") {
		return false
	}
	rest := line[3:]
	return rest == "" || rest[0] == ' ' || rest[0] == '\t'
}

func continueYAMLPrefix(normalized string) []string {
	lines := strings.Split(normalized, "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func continueFreshYAML(prefix []string, models []string, key string, eol string) []byte {
	fresh := []string{"name: Raytone Edge", "version: 1.0.0", "schema: v1", "models:"}
	fresh = append(fresh, continueYAMLItemLines(models, key, "  ")...)
	insert := len(prefix)
	for i, line := range prefix {
		if continueYAMLDocEnd(line) {
			insert = i
			break
		}
	}
	out := make([]string, 0, len(prefix)+len(fresh))
	out = append(out, prefix[:insert]...)
	out = append(out, fresh...)
	out = append(out, prefix[insert:]...)
	return []byte(strings.Join(out, eol) + eol)
}

func continueYAMLStringNode(node *yaml.Node) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", false
	}
	return node.Value, true
}

func continueYAMLMappingField(node *yaml.Node, key string) (*yaml.Node, bool) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, false
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1], true
		}
	}
	return nil, false
}

func continueYAMLItemIsOurs(item *yaml.Node) bool {
	if item.Kind != yaml.MappingNode {
		return false
	}
	fields := object{}
	for i := 0; i < len(item.Content); i += 2 {
		text, _ := continueYAMLStringNode(item.Content[i+1])
		fields[item.Content[i].Value] = text
	}
	return continueOwned(fields)
}

func sameYAMLNode(a, b *yaml.Node) bool {
	if a.Kind != b.Kind || a.Tag != b.Tag || a.Value != b.Value || len(a.Content) != len(b.Content) {
		return false
	}
	for i, c := range a.Content {
		if !sameYAMLNode(c, b.Content[i]) {
			return false
		}
	}
	return true
}

func preservesPersonalYAML(before, after *yaml.Node) bool {
	var kept []*yaml.Node
	for i := 0; i < len(before.Content); i += 2 {
		k, v := before.Content[i], before.Content[i+1]
		current, ok := continueYAMLMappingField(after, k.Value)
		if !ok {
			return false
		}
		if k.Value != "models" {
			if !sameYAMLNode(v, current) {
				return false
			}
			continue
		}
		for _, item := range v.Content {
			if !continueYAMLItemIsOurs(item) {
				kept = append(kept, item)
			}
		}
	}
	seq, ok := continueYAMLMappingField(after, "models")
	if !ok {
		return false
	}
	for _, item := range seq.Content {
		if continueYAMLItemIsOurs(item) {
			continue
		}
		if len(kept) == 0 || !sameYAMLNode(kept[0], item) {
			return false
		}
		kept = kept[1:]
	}
	return len(kept) == 0
}

func continueScanYAML(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return continueErrYAMLShape
	}
	switch node.Kind {
	case yaml.MappingNode:
		seen := make(map[string]bool)
		for i := 0; i < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			if keyNode.Kind != yaml.ScalarNode {
				return continueErrYAMLShape
			}
			if keyNode.Value == "<<" || keyNode.Tag == "!!merge" {
				return continueErrYAMLShape
			}
			if seen[keyNode.Value] {
				return continueErrYAMLShape
			}
			seen[keyNode.Value] = true
			if err := continueScanYAML(node.Content[i+1]); err != nil {
				return err
			}
		}
	case yaml.SequenceNode, yaml.DocumentNode:
		for _, child := range node.Content {
			if err := continueScanYAML(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func continueSeqIndent(line string) (int, bool) {
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || line[i] != '-' {
		return 0, false
	}
	if i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t' {
		return i, true
	}
	return 0, false
}

func continueModelsRemainder(line string) (string, bool) {
	trimmed := strings.TrimPrefix(line, "models")
	if len(trimmed) == len(line) {
		for _, quote := range []byte{'\'', '"'} {
			prefix := string(quote) + "models" + string(quote)
			if strings.HasPrefix(line, prefix) {
				trimmed = strings.TrimPrefix(line, prefix)
				break
			}
		}
	}
	if len(trimmed) == len(line) {
		return "", false
	}
	j := 0
	for j < len(trimmed) && (trimmed[j] == ' ' || trimmed[j] == '\t') {
		j++
	}
	if j >= len(trimmed) || trimmed[j] != ':' {
		return "", false
	}
	return trimmed[j+1:], true
}

func continueSplitLineComment(remainder string) (string, string) {
	trimmed := strings.TrimSpace(remainder)
	if trimmed == "" {
		return "", ""
	}
	if trimmed[0] == '#' {
		return "", trimmed
	}
	hash := strings.IndexByte(trimmed, '#')
	if hash >= 0 {
		return strings.TrimSpace(trimmed[:hash]), trimmed[hash:]
	}
	return trimmed, ""
}

func continueValidateYAMLOutput(before *yaml.Node, out []byte, models []string, key string) error {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(&doc); err != nil {
		return continueErrYAMLShape
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return continueErrYAMLShape
	}
	if len(doc.Content) != 1 {
		return continueErrYAMLShape
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0 {
		return continueErrYAMLShape
	}
	if err := continueScanYAML(root); err != nil {
		return err
	}
	if before != nil && !preservesPersonalYAML(before, root) {
		return continueErrYAMLShape
	}
	modelsNode, ok := continueYAMLMappingField(root, "models")
	if !ok || modelsNode.Kind != yaml.SequenceNode || modelsNode.Style&yaml.FlowStyle != 0 || len(modelsNode.Content) < len(models) {
		return continueErrYAMLShape
	}
	start := len(modelsNode.Content) - len(models)
	for i, model := range models {
		item := modelsNode.Content[start+i]
		if !continueYAMLItemIsOurs(item) {
			return continueErrYAMLShape
		}
		modelNode, _ := continueYAMLMappingField(item, "model")
		gotModel, ok := continueYAMLStringNode(modelNode)
		if !ok || gotModel != model {
			return continueErrYAMLShape
		}
		keyNode, _ := continueYAMLMappingField(item, "apiKey")
		gotKey, ok := continueYAMLStringNode(keyNode)
		if !ok || gotKey != key {
			return continueErrYAMLShape
		}
	}
	return nil
}

func continueFinishYAML(before *yaml.Node, out []byte, models []string, key string) ([]byte, error) {
	if err := continueValidateYAMLOutput(before, out, models, key); err != nil {
		return nil, err
	}
	return out, nil
}

func continueMergeYAML(original []byte, models []string, key string) ([]byte, error) {
	source := string(original)
	eol := "\n"
	if strings.Contains(source, "\r\n") {
		eol = "\r\n"
	}
	withoutCRLF := strings.ReplaceAll(source, "\r\n", "")
	if strings.ContainsRune(withoutCRLF, '\r') {
		return nil, continueErrYAML
	}
	normalized := strings.ReplaceAll(source, "\r\n", "\n")
	if strings.TrimSpace(normalized) == "" {
		return continueFinishYAML(nil, continueFreshYAML(nil, models, key, eol), models, key)
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader([]byte(normalized)))
	err := dec.Decode(&doc)
	if err == io.EOF {
		return continueFinishYAML(nil, continueFreshYAML(continueYAMLPrefix(normalized), models, key, eol), models, key)
	}
	if err != nil {
		return nil, continueErrYAML
	}
	var extra yaml.Node
	if extraErr := dec.Decode(&extra); extraErr != io.EOF {
		return nil, continueErrYAMLShape
	}
	if len(doc.Content) == 0 {
		return continueFinishYAML(nil, continueFreshYAML(continueYAMLPrefix(normalized), models, key, eol), models, key)
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" && strings.TrimSpace(root.Value) == "" {
		return continueFinishYAML(nil, continueFreshYAML(continueYAMLPrefix(normalized), models, key, eol), models, key)
	}
	if root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0 {
		return nil, continueErrYAMLShape
	}
	if err := continueScanYAML(root); err != nil {
		return nil, err
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var modelsKey *yaml.Node
	var modelsValue *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "models" {
			modelsKey = root.Content[i]
			modelsValue = root.Content[i+1]
			break
		}
	}
	if modelsKey == nil {
		insertPoint := len(lines)
		scan := len(lines) - 1
		for scan >= 0 {
			trimmed := strings.TrimSpace(lines[scan])
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				scan--
				continue
			}
			if continueYAMLDocEnd(lines[scan]) {
				insertPoint = scan
			}
			break
		}
		before := append([]string(nil), lines[:insertPoint]...)
		after := append([]string(nil), lines[insertPoint:]...)
		if len(before) > 0 && strings.TrimSpace(before[len(before)-1]) != "" {
			before = append(before, "")
		}
		next := make([]string, 0, len(lines)+len(models)*5+2)
		next = append(next, before...)
		next = append(next, "models:")
		next = append(next, continueYAMLItemLines(models, key, "  ")...)
		next = append(next, after...)
		for len(next) > 0 && next[len(next)-1] == "" {
			next = next[:len(next)-1]
		}
		return continueFinishYAML(root, []byte(strings.Join(next, eol)+eol), models, key)
	}
	if modelsKey.Column != 1 || modelsKey.Line < 1 || modelsKey.Line > len(lines) {
		return nil, continueErrYAMLShape
	}
	modelsIndex := modelsKey.Line - 1
	remainder, ok := continueModelsRemainder(lines[modelsIndex])
	if !ok {
		return nil, continueErrYAMLShape
	}
	inlineValue, comment := continueSplitLineComment(remainder)
	var seq *yaml.Node
	emptyFlow := false
	if inlineValue == "[]" {
		if modelsValue.Kind != yaml.SequenceNode || len(modelsValue.Content) != 0 || modelsValue.Style&yaml.FlowStyle == 0 {
			return nil, continueErrYAMLInline
		}
		emptyFlow = true
	} else if inlineValue == "" {
		if modelsValue.Kind == yaml.SequenceNode {
			if modelsValue.Style&yaml.FlowStyle != 0 {
				if len(modelsValue.Content) != 0 {
					return nil, continueErrYAMLInline
				}
				emptyFlow = true
			} else {
				seq = modelsValue
			}
		} else if modelsValue.Kind == yaml.ScalarNode && modelsValue.Tag == "!!null" && strings.TrimSpace(modelsValue.Value) == "" {
			seq = &yaml.Node{Kind: yaml.SequenceNode}
		} else {
			return nil, continueErrYAMLInline
		}
	} else {
		return nil, continueErrYAMLInline
	}
	if emptyFlow {
		if comment != "" {
			lines[modelsIndex] = "models: " + comment
		} else {
			lines[modelsIndex] = "models:"
		}
		seq = &yaml.Node{Kind: yaml.SequenceNode}
	}
	blockEnd := modelsIndex + 1
	for blockEnd < len(lines) {
		line := lines[blockEnd]
		if strings.TrimSpace(line) == "" {
			blockEnd++
			continue
		}
		_, dash := continueSeqIndent(line)
		if line[0] == ' ' || line[0] == '\t' || dash || strings.HasPrefix(strings.TrimSpace(line), "#") {
			blockEnd++
			continue
		}
		break
	}
	blockLines := lines[modelsIndex+1 : blockEnd]
	if emptyFlow {
		for _, line := range blockLines {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				return nil, continueErrYAMLShape
			}
		}
	}
	dashLines := make([]int, 0)
	dashIndents := make([]int, 0)
	baseIndent := -1
	for index, line := range blockLines {
		if indent, ok := continueSeqIndent(line); ok {
			dashLines = append(dashLines, index)
			dashIndents = append(dashIndents, indent)
			if baseIndent == -1 || indent < baseIndent {
				baseIndent = indent
			}
		}
	}
	starts := make([]int, 0)
	for i, lineIndex := range dashLines {
		if dashIndents[i] == baseIndent {
			starts = append(starts, lineIndex)
		}
	}
	if len(starts) != len(seq.Content) {
		return nil, continueErrYAMLShape
	}
	indentText := "  "
	if len(starts) > 0 {
		indentText = blockLines[starts[0]][:baseIndent]
	}
	rebuilt := make([]string, 0, len(blockLines)+len(models)*5)
	cursor := 0
	for i := 0; i < len(starts); i++ {
		start := starts[i]
		end := len(blockLines)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		rebuilt = append(rebuilt, blockLines[cursor:start]...)
		contentEnd := end
		for contentEnd > start {
			trimmed := strings.TrimSpace(blockLines[contentEnd-1])
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				contentEnd--
				continue
			}
			break
		}
		if continueYAMLItemIsOurs(seq.Content[i]) {
			rebuilt = append(rebuilt, blockLines[contentEnd:end]...)
		} else {
			rebuilt = append(rebuilt, blockLines[start:end]...)
		}
		cursor = end
	}
	rebuilt = append(rebuilt, blockLines[cursor:]...)
	insertAt := len(rebuilt)
	for insertAt > 0 {
		trimmed := strings.TrimSpace(rebuilt[insertAt-1])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			insertAt--
			continue
		}
		break
	}
	newItems := continueYAMLItemLines(models, key, indentText)
	withNew := make([]string, 0, len(rebuilt)+len(newItems))
	withNew = append(withNew, rebuilt[:insertAt]...)
	withNew = append(withNew, newItems...)
	withNew = append(withNew, rebuilt[insertAt:]...)
	nextLines := make([]string, 0, len(lines)+len(newItems))
	nextLines = append(nextLines, lines[:modelsIndex+1]...)
	nextLines = append(nextLines, withNew...)
	nextLines = append(nextLines, lines[blockEnd:]...)
	for len(nextLines) > 0 && nextLines[len(nextLines)-1] == "" {
		nextLines = nextLines[:len(nextLines)-1]
	}
	return continueFinishYAML(root, []byte(strings.Join(nextLines, eol)+eol), models, key)
}
