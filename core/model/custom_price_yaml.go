package model

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

type strictYAMLField struct {
	canonical string
	decode    func(*yaml.Node) error
}

func resolveStrictYAMLNode(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}

	return node
}

func isStrictYAMLNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Tag == "!!null"
}

func registerStrictYAMLFieldAliases(
	fields map[string]strictYAMLField,
	field strictYAMLField,
	aliases ...string,
) {
	fields[field.canonical] = field
	for _, alias := range aliases {
		fields[alias] = field
	}
}

type strictYAMLPair struct {
	key   *yaml.Node
	value *yaml.Node
}

// maxStrictYAMLMergeDepth bounds the chain of merge keys, which may refer to
// the mapping that holds them.
const maxStrictYAMLMergeDepth = 32

// isStrictYAMLMergeKey reports whether a key merges another mapping with "<<".
func isStrictYAMLMergeKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.Value == "<<" &&
		(key.Tag == "" || key.Tag == "!" || key.Tag == "!!merge")
}

// strictYAMLMappingPairs lists the key and value nodes of a mapping, followed
// by those of the mappings its merge key refers to. The pairs keep the order in
// which their keys take precedence.
func strictYAMLMappingPairs(
	node *yaml.Node,
	typeName string,
	depth int,
) ([]strictYAMLPair, error) {
	if depth > maxStrictYAMLMergeDepth {
		return nil, fmt.Errorf("%s: merge keys are nested too deeply", typeName)
	}

	pairs := make([]strictYAMLPair, 0, len(node.Content)/2)
	seenKeys := make(map[string]struct{}, len(node.Content)/2)

	var mergeNode *yaml.Node

	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := node.Content[i]

		if isStrictYAMLMergeKey(keyNode) {
			// As in yaml.v3, only the last merge key of a mapping counts.
			mergeNode = node.Content[i+1]

			continue
		}

		if keyNode.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s: key must be a string", typeName)
		}

		if _, ok := seenKeys[keyNode.Value]; ok {
			return nil, fmt.Errorf("%s: duplicate key %q", typeName, keyNode.Value)
		}

		seenKeys[keyNode.Value] = struct{}{}

		pairs = append(pairs, strictYAMLPair{key: keyNode, value: node.Content[i+1]})
	}

	if mergeNode == nil {
		return pairs, nil
	}

	merged, err := strictYAMLMergedMappings(mergeNode, typeName)
	if err != nil {
		return nil, err
	}

	for _, mapping := range merged {
		mergedPairs, err := strictYAMLMappingPairs(mapping, typeName, depth+1)
		if err != nil {
			return nil, err
		}

		pairs = append(pairs, mergedPairs...)
	}

	return pairs, nil
}

// strictYAMLMergedMappings returns the mappings a merge key refers to.
func strictYAMLMergedMappings(node *yaml.Node, typeName string) ([]*yaml.Node, error) {
	node = resolveStrictYAMLNode(node)

	err := fmt.Errorf("%s: merge key requires a mapping or a sequence of mappings", typeName)

	switch node.Kind {
	case yaml.MappingNode:
		return []*yaml.Node{node}, nil
	case yaml.SequenceNode:
		mappings := make([]*yaml.Node, 0, len(node.Content))

		for i := range node.Content {
			element := resolveStrictYAMLNode(node.Content[i])
			if element.Kind != yaml.MappingNode {
				return nil, err
			}

			mappings = append(mappings, element)
		}

		return mappings, nil
	default:
		return nil, err
	}
}

func decodeStrictYAMLMapping(
	node *yaml.Node,
	typeName string,
	fields map[string]strictYAMLField,
) error {
	node = resolveStrictYAMLNode(node)
	if isStrictYAMLNull(node) {
		return nil
	}

	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: expected YAML mapping, got %s", typeName, node.ShortTag())
	}

	pairs, err := strictYAMLMappingPairs(node, typeName, 0)
	if err != nil {
		return err
	}

	seenFields := make(map[string]string, len(pairs))
	seenKeys := make(map[string]struct{}, len(pairs))

	for _, pair := range pairs {
		key := pair.key.Value

		// A key merged with "<<" only counts where the mapping does not set it.
		if _, ok := seenKeys[key]; ok {
			continue
		}

		seenKeys[key] = struct{}{}

		field, ok := fields[key]
		if !ok {
			return fmt.Errorf("%s: unknown key %q", typeName, key)
		}

		if previousKey, ok := seenFields[field.canonical]; ok {
			return fmt.Errorf("%s: conflicting keys %q and %q", typeName, previousKey, key)
		}

		seenFields[field.canonical] = key

		if err := field.decode(pair.value); err != nil {
			return fmt.Errorf("%s: key %q: %w", typeName, key, err)
		}
	}

	return nil
}

func strictYAMLFloat64Field(
	canonical string,
	target *ZeroNullFloat64,
) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = 0
				return nil
			}

			var value float64
			if err := node.Decode(&value); err != nil {
				return err
			}

			*target = ZeroNullFloat64(value)

			return nil
		},
	}
}

func strictYAMLInt64Field(
	canonical string,
	target *ZeroNullInt64,
) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = 0
				return nil
			}

			var value int64
			if err := node.Decode(&value); err != nil {
				return err
			}

			*target = ZeroNullInt64(value)

			return nil
		},
	}
}

func strictYAMLPlainInt64Field(canonical string, target *int64) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = 0
				return nil
			}

			return node.Decode(target)
		},
	}
}

func strictYAMLStringField(canonical string, target *string) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = ""
				return nil
			}

			return node.Decode(target)
		},
	}
}

func strictYAMLStringSliceField(canonical string, target *[]string) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = nil
				return nil
			}

			var value []string
			if err := node.Decode(&value); err != nil {
				return err
			}

			*target = value

			return nil
		},
	}
}

func strictYAMLBoolPtrField(canonical string, target **bool) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = nil
				return nil
			}

			var value bool
			if err := node.Decode(&value); err != nil {
				return err
			}

			*target = &value

			return nil
		},
	}
}

func strictYAMLPriceConditionField(
	canonical string,
	target *PriceCondition,
) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			return node.Decode(target)
		},
	}
}

func strictYAMLPriceField(canonical string, target *Price) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			return node.Decode(target)
		},
	}
}

func strictYAMLConditionalPricesField(
	canonical string,
	target *[]ConditionalPrice,
) strictYAMLField {
	return strictYAMLField{
		canonical: canonical,
		decode: func(node *yaml.Node) error {
			node = resolveStrictYAMLNode(node)
			if isStrictYAMLNull(node) {
				*target = nil
				return nil
			}

			var value []ConditionalPrice
			if err := node.Decode(&value); err != nil {
				return err
			}

			*target = value

			return nil
		},
	}
}

func (p *PriceCondition) UnmarshalYAML(value *yaml.Node) error {
	var decoded PriceCondition

	fields := make(map[string]strictYAMLField, 28)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("input_token_min", &decoded.InputTokenMin),
		"inputtokenmin",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("input_token_max", &decoded.InputTokenMax),
		"inputtokenmax",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("output_token_min", &decoded.OutputTokenMin),
		"outputtokenmin",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("output_token_max", &decoded.OutputTokenMax),
		"outputtokenmax",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("start_time", &decoded.StartTime),
		"starttime",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLPlainInt64Field("end_time", &decoded.EndTime),
		"endtime",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLStringField("daily_start_time", &decoded.DailyStartTime),
		"dailystarttime",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLStringField("daily_end_time", &decoded.DailyEndTime),
		"dailyendtime",
	)
	registerStrictYAMLFieldAliases(fields, strictYAMLStringField("timezone", &decoded.Timezone))
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLStringSliceField("resolution", &decoded.Resolution),
	)
	registerStrictYAMLFieldAliases(fields, strictYAMLStringSliceField("quality", &decoded.Quality))
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLStringField("service_tier", &decoded.ServiceTier),
		"servicetier",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLBoolPtrField("input_media", &decoded.InputMedia),
		"inputmedia",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLBoolPtrField("input_video", &decoded.InputVideo),
		"inputvideo",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLBoolPtrField("output_audio", &decoded.OutputAudio),
		"outputaudio",
	)

	if err := decodeStrictYAMLMapping(value, "price condition", fields); err != nil {
		return err
	}

	*p = decoded

	return nil
}

func (c *ConditionalPrice) UnmarshalYAML(value *yaml.Node) error {
	var decoded ConditionalPrice

	fields := map[string]strictYAMLField{
		"condition": strictYAMLPriceConditionField("condition", &decoded.Condition),
		"price":     strictYAMLPriceField("price", &decoded.Price),
	}

	if err := decodeStrictYAMLMapping(value, "conditional price", fields); err != nil {
		return err
	}

	*c = decoded

	return nil
}

func (p *Price) UnmarshalYAML(value *yaml.Node) error {
	var decoded Price

	fields := make(map[string]strictYAMLField, 36)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("per_request_price", &decoded.PerRequestPrice),
		"perrequestprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("input_price", &decoded.InputPrice),
		"inputprice",
		"input",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("input_price_unit", &decoded.InputPriceUnit),
		"inputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("image_input_price", &decoded.ImageInputPrice),
		"imageinputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("image_input_price_unit", &decoded.ImageInputPriceUnit),
		"imageinputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("audio_input_price", &decoded.AudioInputPrice),
		"audioinputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("audio_input_price_unit", &decoded.AudioInputPriceUnit),
		"audioinputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("video_input_price", &decoded.VideoInputPrice),
		"videoinputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("video_input_price_unit", &decoded.VideoInputPriceUnit),
		"videoinputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("output_price", &decoded.OutputPrice),
		"outputprice",
		"output",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("output_price_unit", &decoded.OutputPriceUnit),
		"outputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("image_output_price", &decoded.ImageOutputPrice),
		"imageoutputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("image_output_price_unit", &decoded.ImageOutputPriceUnit),
		"imageoutputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("audio_output_price", &decoded.AudioOutputPrice),
		"audiooutputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("audio_output_price_unit", &decoded.AudioOutputPriceUnit),
		"audiooutputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("thinking_mode_output_price", &decoded.ThinkingModeOutputPrice),
		"thinkingmodeoutputprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field(
			"thinking_mode_output_price_unit",
			&decoded.ThinkingModeOutputPriceUnit,
		),
		"thinkingmodeoutputpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("cached_price", &decoded.CachedPrice),
		"cachedprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("cached_price_unit", &decoded.CachedPriceUnit),
		"cachedpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("cache_creation_price", &decoded.CacheCreationPrice),
		"cachecreationprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("cache_creation_hour_price", &decoded.CacheCreationHourPrice),
		"cachecreationhourprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("cache_creation_price_unit", &decoded.CacheCreationPriceUnit),
		"cachecreationpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLFloat64Field("web_search_price", &decoded.WebSearchPrice),
		"websearchprice",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLInt64Field("web_search_price_unit", &decoded.WebSearchPriceUnit),
		"websearchpriceunit",
	)
	registerStrictYAMLFieldAliases(
		fields,
		strictYAMLConditionalPricesField("conditional_prices", &decoded.ConditionalPrices),
		"conditionalprices",
	)

	if err := decodeStrictYAMLMapping(value, "price", fields); err != nil {
		return err
	}

	*p = decoded

	return nil
}
