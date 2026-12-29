package model

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

type PriceCondition struct {
	InputTokenMin  int64    `json:"input_token_min,omitempty"`
	InputTokenMax  int64    `json:"input_token_max,omitempty"`
	OutputTokenMin int64    `json:"output_token_min,omitempty"`
	OutputTokenMax int64    `json:"output_token_max,omitempty"`
	StartTime      int64    `json:"start_time,omitempty"`       // Unix timestamp, 0 means no start limit
	EndTime        int64    `json:"end_time,omitempty"`         // Unix timestamp, 0 means no end limit
	DailyStartTime string   `json:"daily_start_time,omitempty"` // HH:mm, inclusive
	DailyEndTime   string   `json:"daily_end_time,omitempty"`   // HH:mm, exclusive; earlier than start crosses midnight
	Timezone       string   `json:"timezone,omitempty"`         // IANA timezone for the daily time range
	Resolution     []string `json:"resolution,omitempty"`
	Quality        []string `json:"quality,omitempty"`
	ServiceTier    string   `json:"service_tier,omitempty"`
	InputMedia     *bool    `json:"input_media,omitempty"`
	InputVideo     *bool    `json:"input_video,omitempty"`
	OutputAudio    *bool    `json:"output_audio,omitempty"`
}

type ConditionalPrice struct {
	Condition PriceCondition `json:"condition"`
	Price     Price          `json:"price"`
}

type Price struct {
	PerRequestPrice ZeroNullFloat64 `json:"per_request_price,omitempty"`

	InputPrice     ZeroNullFloat64 `json:"input_price,omitempty"`
	InputPriceUnit ZeroNullInt64   `json:"input_price_unit,omitempty"`

	ImageInputPrice     ZeroNullFloat64 `json:"image_input_price,omitempty"`
	ImageInputPriceUnit ZeroNullInt64   `json:"image_input_price_unit,omitempty"`

	AudioInputPrice     ZeroNullFloat64 `json:"audio_input_price,omitempty"`
	AudioInputPriceUnit ZeroNullInt64   `json:"audio_input_price_unit,omitempty"`

	VideoInputPrice     ZeroNullFloat64 `json:"video_input_price,omitempty"`
	VideoInputPriceUnit ZeroNullInt64   `json:"video_input_price_unit,omitempty"`

	OutputPrice     ZeroNullFloat64 `json:"output_price,omitempty"`
	OutputPriceUnit ZeroNullInt64   `json:"output_price_unit,omitempty"`

	ImageOutputPrice     ZeroNullFloat64 `json:"image_output_price,omitempty"`
	ImageOutputPriceUnit ZeroNullInt64   `json:"image_output_price_unit,omitempty"`

	AudioOutputPrice     ZeroNullFloat64 `json:"audio_output_price,omitempty"`
	AudioOutputPriceUnit ZeroNullInt64   `json:"audio_output_price_unit,omitempty"`

	// when ThinkingModeOutputPrice and ReasoningTokens are not 0, OutputPrice and OutputPriceUnit
	// will be overwritten
	ThinkingModeOutputPrice     ZeroNullFloat64 `json:"thinking_mode_output_price,omitempty"`
	ThinkingModeOutputPriceUnit ZeroNullInt64   `json:"thinking_mode_output_price_unit,omitempty"`

	CachedPrice     ZeroNullFloat64 `json:"cached_price,omitempty"`
	CachedPriceUnit ZeroNullInt64   `json:"cached_price_unit,omitempty"`

	CacheCreationPrice     ZeroNullFloat64 `json:"cache_creation_price,omitempty"`
	CacheCreationPriceUnit ZeroNullInt64   `json:"cache_creation_price_unit,omitempty"`

	WebSearchPrice     ZeroNullFloat64 `json:"web_search_price,omitempty"`
	WebSearchPriceUnit ZeroNullInt64   `json:"web_search_price_unit,omitempty"`

	ConditionalPrices []ConditionalPrice `gorm:"serializer:fastjson;type:text" json:"conditional_prices,omitempty"`
}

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

func normalizeServiceTier(serviceTier string) string {
	normalized := strings.ToLower(strings.TrimSpace(serviceTier))
	if normalized == "fast" {
		return "priority"
	}

	return normalized
}

func isAllowedServiceTier(serviceTier string) bool {
	switch normalizeServiceTier(serviceTier) {
	case "", "auto", "default", "flex", "scale", "priority":
		return true
	default:
		return false
	}
}

func serviceTierOverlap(serviceTier1, serviceTier2 string) bool {
	normalized1 := normalizeServiceTier(serviceTier1)
	normalized2 := normalizeServiceTier(serviceTier2)

	// Empty means wildcard (applies to any tier).
	if normalized1 == "" || normalized2 == "" {
		return true
	}

	return normalized1 == normalized2
}

func resolutionConditionValuesOverlap(values1, values2 []string) bool {
	normalized1 := normalizeResolutionConditionValues(values1)
	normalized2 := normalizeResolutionConditionValues(values2)

	if len(normalized1) == 0 || len(normalized2) == 0 {
		return true
	}

	for _, value1 := range normalized1 {
		if slices.Contains(normalized2, value1) {
			return true
		}
	}

	return false
}

func qualityConditionValuesOverlap(values1, values2 []string) bool {
	normalized1 := normalizeQualityConditionValues(values1)
	normalized2 := normalizeQualityConditionValues(values2)

	if len(normalized1) == 0 || len(normalized2) == 0 {
		return true
	}

	for _, value1 := range normalized1 {
		if slices.Contains(normalized2, value1) {
			return true
		}
	}

	return false
}

func boolConditionOverlap(value1, value2 *bool) bool {
	if value1 == nil || value2 == nil {
		return true
	}

	return *value1 == *value2
}

func parseDailyTime(value string) (int, error) {
	if len(value) != len("00:00") || value[2] != ':' ||
		value[0] < '0' || value[0] > '9' || value[1] < '0' || value[1] > '9' ||
		value[3] < '0' || value[3] > '9' || value[4] < '0' || value[4] > '9' {
		return 0, errors.New("must use HH:mm format")
	}

	parsed, err := time.Parse("15:04", value)
	if err != nil {
		return 0, fmt.Errorf("must use HH:mm format: %w", err)
	}

	return parsed.Hour()*60*60 + parsed.Minute()*60, nil
}

type dailyTimeInterval struct {
	start int
	end   int
}

var priceTimezoneLocations sync.Map

func loadPriceTimezone(value string) (*time.Location, error) {
	if cached, ok := priceTimezoneLocations.Load(value); ok {
		location, valid := cached.(*time.Location)
		if valid {
			return location, nil
		}
	}

	location, err := time.LoadLocation(value)
	if err != nil {
		return nil, err
	}

	cached, _ := priceTimezoneLocations.LoadOrStore(value, location)

	cachedLocation, valid := cached.(*time.Location)
	if !valid {
		return nil, errors.New("invalid cached price timezone location")
	}

	return cachedLocation, nil
}

func dailyTimeIntervals(start, end string) ([]dailyTimeInterval, bool) {
	startSecond, startErr := parseDailyTime(start)

	endSecond, endErr := parseDailyTime(end)
	if startErr != nil || endErr != nil || startSecond == endSecond {
		return nil, false
	}

	if startSecond < endSecond {
		return []dailyTimeInterval{{start: startSecond, end: endSecond}}, true
	}

	return []dailyTimeInterval{
		{start: startSecond, end: 24 * 60 * 60},
		{start: 0, end: endSecond},
	}, true
}

func dailyTimeRangeOverlap(condition1, condition2 PriceCondition) bool {
	if condition1.DailyStartTime == "" || condition1.DailyEndTime == "" ||
		condition2.DailyStartTime == "" || condition2.DailyEndTime == "" {
		return true
	}

	if strings.TrimSpace(condition1.Timezone) != strings.TrimSpace(condition2.Timezone) {
		// Differently zoned daily ranges can overlap depending on the date and DST.
		return true
	}

	intervals1, valid1 := dailyTimeIntervals(condition1.DailyStartTime, condition1.DailyEndTime)

	intervals2, valid2 := dailyTimeIntervals(condition2.DailyStartTime, condition2.DailyEndTime)
	if !valid1 || !valid2 {
		return true
	}

	for _, interval1 := range intervals1 {
		for _, interval2 := range intervals2 {
			if interval1.end > interval2.start && interval1.start < interval2.end {
				return true
			}
		}
	}

	return false
}

func dailyTimeRangeMatches(condition PriceCondition, at time.Time) bool {
	if condition.DailyStartTime == "" && condition.DailyEndTime == "" {
		return true
	}

	intervals, valid := dailyTimeIntervals(condition.DailyStartTime, condition.DailyEndTime)
	if !valid {
		return false
	}

	location, err := loadPriceTimezone(strings.TrimSpace(condition.Timezone))
	if err != nil {
		return false
	}

	localTime := at.In(location)

	secondOfDay := localTime.Hour()*60*60 + localTime.Minute()*60 + localTime.Second()
	for _, interval := range intervals {
		if secondOfDay >= interval.start && secondOfDay < interval.end {
			return true
		}
	}

	return false
}

func priceConditionSpecificity(condition PriceCondition) int {
	specificity := 0

	if normalizeServiceTier(condition.ServiceTier) != "" {
		specificity++
	}

	if len(normalizeResolutionConditionValues(condition.Resolution)) > 0 {
		specificity++
	}

	if len(normalizeQualityConditionValues(condition.Quality)) > 0 {
		specificity++
	}

	if condition.InputVideo != nil {
		specificity++
	}

	if condition.InputMedia != nil {
		specificity++
	}

	if condition.OutputAudio != nil {
		specificity++
	}

	if condition.InputTokenMin > 0 {
		specificity++
	}

	if condition.InputTokenMax > 0 {
		specificity++
	}

	if condition.OutputTokenMin > 0 {
		specificity++
	}

	if condition.OutputTokenMax > 0 {
		specificity++
	}

	if condition.StartTime > 0 {
		specificity++
	}

	if condition.EndTime > 0 {
		specificity++
	}

	if condition.DailyStartTime != "" {
		specificity++
	}

	if condition.DailyEndTime != "" {
		specificity++
	}

	return specificity
}

func priceConditionsHaveDifferentSpecificity(condition1, condition2 PriceCondition) bool {
	return priceConditionSpecificity(condition1) != priceConditionSpecificity(condition2)
}

func resolutionConditionValueMatches(conditionValues []string, value string) bool {
	normalizedConditionValues := normalizeResolutionConditionValues(conditionValues)
	if len(normalizedConditionValues) == 0 {
		return true
	}

	normalizedValue := normalizeResolutionConditionValue(value)

	return slices.Contains(normalizedConditionValues, normalizedValue)
}

func qualityConditionValueMatches(conditionValues []string, value string) bool {
	normalizedConditionValues := normalizeQualityConditionValues(conditionValues)
	if len(normalizedConditionValues) == 0 {
		return true
	}

	normalizedValue := normalizeQualityConditionValue(value)

	return slices.Contains(normalizedConditionValues, normalizedValue)
}

func normalizeResolutionConditionValues(values []string) []string {
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = normalizeResolutionConditionValue(value)
		if value != "" {
			normalized = append(normalized, value)
		}
	}

	return normalized
}

func normalizeResolutionConditionValue(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.ReplaceAll(value, "×", "x")
	value = strings.ReplaceAll(value, "*", "x")

	return strings.ReplaceAll(value, " ", "")
}

func normalizeQualityConditionValues(values []string) []string {
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = normalizeQualityConditionValue(value)
		if value != "" {
			normalized = append(normalized, value)
		}
	}

	return normalized
}

func normalizeQualityConditionValue(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))

	return strings.ReplaceAll(value, " ", "")
}

func fuzzyResolutionValueMatches(conditionValues []string, value string) bool {
	normalizedConditionValues := normalizeFuzzyResolutionConditionValues(conditionValues)
	if len(normalizedConditionValues) == 0 {
		return true
	}

	for _, normalizedValue := range normalizeFuzzyResolutionConditionValue(value) {
		if slices.Contains(normalizedConditionValues, normalizedValue) {
			return true
		}
	}

	return false
}

func normalizeFuzzyResolutionConditionValues(values []string) []string {
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		normalized = append(normalized, normalizeFuzzyResolutionConditionValue(value)...)
	}

	return slices.Compact(normalized)
}

func normalizeFuzzyResolutionConditionValue(value string) []string {
	normalized := normalizeResolutionConditionValue(value)
	if normalized == "" {
		return nil
	}

	values := []string{normalized}
	if resolution := videoResolutionTier(normalized); resolution != "" && resolution != normalized {
		values = append(values, resolution)
	}

	return values
}

func videoResolutionTier(value string) string {
	width, height, ok := parseResolutionDimensions(value)
	if !ok {
		return ""
	}

	shortSide := min(width, height)
	switch {
	case shortSide >= 2000:
		return "4k"
	case shortSide >= 1000:
		return "1080p"
	case shortSide >= 700:
		return "720p"
	case shortSide >= 400:
		return "480p"
	default:
		return ""
	}
}

func parseResolutionDimensions(value string) (int, int, bool) {
	parts := strings.Split(value, "x")
	if len(parts) != 2 {
		return 0, 0, false
	}

	width, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}

	height, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}

	return width, height, width > 0 && height > 0
}

func validateDailyTimeCondition(condition PriceCondition, index int) error {
	hasDailyStart := condition.DailyStartTime != ""
	hasDailyEnd := condition.DailyEndTime != ""

	if hasDailyStart != hasDailyEnd {
		return fmt.Errorf(
			"conditional price %d: daily start time and daily end time must be set together",
			index,
		)
	}

	if !hasDailyStart {
		if strings.TrimSpace(condition.Timezone) != "" {
			return fmt.Errorf("conditional price %d: timezone requires a daily time range", index)
		}

		return nil
	}

	startSecond, err := parseDailyTime(condition.DailyStartTime)
	if err != nil {
		return fmt.Errorf("conditional price %d: invalid daily start time: %w", index, err)
	}

	endSecond, err := parseDailyTime(condition.DailyEndTime)
	if err != nil {
		return fmt.Errorf("conditional price %d: invalid daily end time: %w", index, err)
	}

	if startSecond == endSecond {
		return fmt.Errorf(
			"conditional price %d: daily start time must differ from daily end time",
			index,
		)
	}

	timezone := strings.TrimSpace(condition.Timezone)
	if timezone == "" {
		return fmt.Errorf(
			"conditional price %d: timezone is required for a daily time range",
			index,
		)
	}

	if _, err := loadPriceTimezone(timezone); err != nil {
		return fmt.Errorf("conditional price %d: invalid timezone %q: %w", index, timezone, err)
	}

	return nil
}

func (p *Price) ValidateConditionalPrices() error {
	if len(p.ConditionalPrices) == 0 {
		return nil
	}

	for i, conditionalPrice := range p.ConditionalPrices {
		condition := conditionalPrice.Condition

		if !isAllowedServiceTier(condition.ServiceTier) {
			return fmt.Errorf(
				"conditional price %d: invalid service tier %q (allowed: auto, default, flex, scale, priority, fast)",
				i,
				condition.ServiceTier,
			)
		}

		// Validate individual condition ranges
		if condition.InputTokenMin > 0 && condition.InputTokenMax > 0 {
			if condition.InputTokenMin > condition.InputTokenMax {
				return fmt.Errorf(
					"conditional price %d: input token min (%d) cannot be greater than max (%d)",
					i,
					condition.InputTokenMin,
					condition.InputTokenMax,
				)
			}
		}

		if condition.OutputTokenMin > 0 && condition.OutputTokenMax > 0 {
			if condition.OutputTokenMin > condition.OutputTokenMax {
				return fmt.Errorf(
					"conditional price %d: output token min (%d) cannot be greater than max (%d)",
					i,
					condition.OutputTokenMin,
					condition.OutputTokenMax,
				)
			}
		}

		// Validate time range
		if condition.StartTime > 0 && condition.EndTime > 0 {
			if condition.StartTime >= condition.EndTime {
				return fmt.Errorf(
					"conditional price %d: start time (%d) must be before end time (%d)",
					i,
					condition.StartTime,
					condition.EndTime,
				)
			}
		}

		if err := validateDailyTimeCondition(condition, i); err != nil {
			return err
		}

		// Same-specificity overlapping conditions are ambiguous because runtime
		// selection keeps the first match when specificity ties.
		for j := i + 1; j < len(p.ConditionalPrices); j++ {
			otherCondition := p.ConditionalPrices[j].Condition
			if priceConditionsHaveDifferentSpecificity(condition, otherCondition) {
				continue
			}

			if !serviceTierOverlap(condition.ServiceTier, otherCondition.ServiceTier) {
				continue
			}

			if !resolutionConditionValuesOverlap(condition.Resolution, otherCondition.Resolution) ||
				!qualityConditionValuesOverlap(condition.Quality, otherCondition.Quality) {
				continue
			}

			if !boolConditionOverlap(condition.InputMedia, otherCondition.InputMedia) ||
				!boolConditionOverlap(condition.InputVideo, otherCondition.InputVideo) ||
				!boolConditionOverlap(condition.OutputAudio, otherCondition.OutputAudio) {
				continue
			}

			// Check input token range overlap
			if hasRangeOverlap(
				condition.InputTokenMin, condition.InputTokenMax,
				otherCondition.InputTokenMin, otherCondition.InputTokenMax,
			) {
				// If input ranges overlap, check if output ranges also overlap
				if hasRangeOverlap(
					condition.OutputTokenMin, condition.OutputTokenMax,
					otherCondition.OutputTokenMin, otherCondition.OutputTokenMax,
				) {
					// If both token ranges overlap, check if time ranges also overlap
					// If time ranges don't overlap, conditions are still valid
					if hasTimeRangeOverlap(
						condition.StartTime, condition.EndTime,
						otherCondition.StartTime, otherCondition.EndTime,
					) && dailyTimeRangeOverlap(condition, otherCondition) {
						return fmt.Errorf(
							"conditional prices %d and %d have overlapping conditions",
							i,
							j,
						)
					}
				}
			}
		}
	}

	return nil
}

// hasRangeOverlap checks if two ranges overlap
// Range is defined by [min, max], where 0 means unbounded
func hasRangeOverlap(min1, max1, min2, max2 int64) bool {
	// Convert 0 to appropriate bounds for comparison
	actualMin1 := min1
	actualMax1 := max1
	actualMin2 := min2
	actualMax2 := max2

	if actualMin1 == 0 {
		actualMin1 = 0
	}

	if actualMax1 == 0 {
		actualMax1 = math.MaxInt64
	}

	if actualMin2 == 0 {
		actualMin2 = 0
	}

	if actualMax2 == 0 {
		actualMax2 = math.MaxInt64
	}

	// Check if ranges overlap: range1.max >= range2.min && range1.min <= range2.max
	return actualMax1 >= actualMin2 && actualMin1 <= actualMax2
}

// hasTimeRangeOverlap checks if two time ranges overlap
// Unlike hasRangeOverlap, this uses strict inequality to allow adjacent time ranges
// Time range is defined by [start, end], where 0 means unbounded
func hasTimeRangeOverlap(start1, end1, start2, end2 int64) bool {
	// Convert 0 to appropriate bounds for comparison
	actualStart1 := start1
	actualEnd1 := end1
	actualStart2 := start2
	actualEnd2 := end2

	if actualStart1 == 0 {
		actualStart1 = 0
	}

	if actualEnd1 == 0 {
		actualEnd1 = math.MaxInt64
	}

	if actualStart2 == 0 {
		actualStart2 = 0
	}

	if actualEnd2 == 0 {
		actualEnd2 = math.MaxInt64
	}

	// Check if ranges overlap with strict inequality: range1.end > range2.start && range1.start < range2.end
	// This allows adjacent ranges like [t1, t2] and [t2, t3] to be considered non-overlapping
	return actualEnd1 > actualStart2 && actualStart1 < actualEnd2
}

func (p *Price) SelectConditionalPrice(
	usage Usage,
	usageContext UsageContext,
) Price {
	return p.SelectConditionalPriceWithOptions(usage, usageContext, PriceSelectionOptions{})
}

type PriceSelectionOptions struct {
	DisableResolutionFuzzyMatch bool
	RequestAt                   time.Time
}

func (p *Price) SelectConditionalPriceWithOptions(
	usage Usage,
	usageContext UsageContext,
	options PriceSelectionOptions,
) Price {
	return p.selectConditionalPrice(usage, usageContext, false, options)
}

func (p *Price) selectConditionalPrice(
	usage Usage,
	usageContext UsageContext,
	fuzzyResolution bool,
	options PriceSelectionOptions,
) Price {
	if len(p.ConditionalPrices) == 0 {
		return *p
	}

	inputTokens := int64(usage.InputTokens)
	outputTokens := int64(usage.OutputTokens)
	usageServiceTier := normalizeServiceTier(usageContext.ServiceTier)

	requestAt := options.RequestAt
	if requestAt.IsZero() {
		requestAt = time.Now()
	}

	currentTime := requestAt.Unix()
	bestSpecificity := -1
	bestProtocolResolutionExact := false
	selectedPrice := Price{}

	for _, conditionalPrice := range p.ConditionalPrices {
		condition := conditionalPrice.Condition
		conditionServiceTier := normalizeServiceTier(condition.ServiceTier)

		// If condition specifies service tier, it must match usage tier.
		if conditionServiceTier != "" && usageServiceTier != conditionServiceTier {
			continue
		}

		if !usageContext.priceConditionMatches(condition, fuzzyResolution) {
			continue
		}

		// Check time range
		if condition.StartTime > 0 && currentTime < condition.StartTime {
			continue
		}

		if condition.EndTime > 0 && currentTime > condition.EndTime {
			continue
		}

		// The absolute range limits the overall lifetime. The daily range then
		// filters each day within that lifetime, so both constraints can apply.
		if !dailyTimeRangeMatches(condition, requestAt) {
			continue
		}

		// Check token ranges
		if condition.InputTokenMin > 0 && inputTokens < condition.InputTokenMin {
			continue
		}

		if condition.InputTokenMax > 0 && inputTokens > condition.InputTokenMax {
			continue
		}

		if condition.OutputTokenMin > 0 && outputTokens < condition.OutputTokenMin {
			continue
		}

		if condition.OutputTokenMax > 0 && outputTokens > condition.OutputTokenMax {
			continue
		}

		specificity := priceConditionSpecificity(condition)

		protocolResolutionExact := usageContext.protocolResolutionExactlyMatches(condition)
		if specificity > bestSpecificity ||
			(specificity == bestSpecificity && protocolResolutionExact && !bestProtocolResolutionExact) {
			bestSpecificity = specificity
			bestProtocolResolutionExact = protocolResolutionExact
			selectedPrice = conditionalPrice.Price
		}
	}

	if bestSpecificity >= 0 {
		return selectedPrice
	}

	if !fuzzyResolution && !options.DisableResolutionFuzzyMatch {
		return p.selectConditionalPrice(usage, usageContext, true, options)
	}

	return *p
}

func (p *Price) GetInputPriceUnit() int64 {
	if p.InputPriceUnit > 0 {
		return int64(p.InputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetImageInputPriceUnit() int64 {
	if p.ImageInputPriceUnit > 0 {
		return int64(p.ImageInputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetAudioInputPriceUnit() int64 {
	if p.AudioInputPriceUnit > 0 {
		return int64(p.AudioInputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetVideoInputPriceUnit() int64 {
	if p.VideoInputPriceUnit > 0 {
		return int64(p.VideoInputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetOutputPriceUnit() int64 {
	if p.OutputPriceUnit > 0 {
		return int64(p.OutputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetImageOutputPriceUnit() int64 {
	if p.ImageOutputPriceUnit > 0 {
		return int64(p.ImageOutputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetAudioOutputPriceUnit() int64 {
	if p.AudioOutputPriceUnit > 0 {
		return int64(p.AudioOutputPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetCachedPriceUnit() int64 {
	if p.CachedPriceUnit > 0 {
		return int64(p.CachedPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetCacheCreationPriceUnit() int64 {
	if p.CacheCreationPriceUnit > 0 {
		return int64(p.CacheCreationPriceUnit)
	}
	return PriceUnit
}

func (p *Price) GetWebSearchPriceUnit() int64 {
	if p.WebSearchPriceUnit > 0 {
		return int64(p.WebSearchPriceUnit)
	}
	return PriceUnit
}

type Usage struct {
	InputTokens         ZeroNullInt64 `json:"input_tokens,omitempty"`
	ImageInputTokens    ZeroNullInt64 `json:"image_input_tokens,omitempty"`
	AudioInputTokens    ZeroNullInt64 `json:"audio_input_tokens,omitempty"`
	VideoInputTokens    ZeroNullInt64 `json:"video_input_tokens,omitempty"`
	OutputTokens        ZeroNullInt64 `json:"output_tokens,omitempty"`
	ImageOutputTokens   ZeroNullInt64 `json:"image_output_tokens,omitempty"`
	AudioOutputTokens   ZeroNullInt64 `json:"audio_output_tokens,omitempty"`
	CachedTokens        ZeroNullInt64 `json:"cached_tokens,omitempty"`
	CacheCreationTokens ZeroNullInt64 `json:"cache_creation_tokens,omitempty"`
	ReasoningTokens     ZeroNullInt64 `json:"reasoning_tokens,omitempty"`
	TotalTokens         ZeroNullInt64 `json:"total_tokens,omitempty"`
	WebSearchCount      ZeroNullInt64 `json:"web_search_count,omitempty"`
}

func (u *Usage) Add(other Usage) {
	u.InputTokens += other.InputTokens
	u.ImageInputTokens += other.ImageInputTokens
	u.AudioInputTokens += other.AudioInputTokens
	u.VideoInputTokens += other.VideoInputTokens
	u.OutputTokens += other.OutputTokens
	u.ImageOutputTokens += other.ImageOutputTokens
	u.AudioOutputTokens += other.AudioOutputTokens
	u.CachedTokens += other.CachedTokens
	u.CacheCreationTokens += other.CacheCreationTokens
	u.ReasoningTokens += other.ReasoningTokens
	u.TotalTokens += other.TotalTokens
	u.WebSearchCount += other.WebSearchCount
}

type UsageContext struct {
	Resolution       string `gorm:"size:32" json:"resolution,omitempty"`
	NativeResolution string `gorm:"size:32" json:"native_resolution,omitempty"`
	Quality          string `gorm:"size:32" json:"quality,omitempty"`
	ServiceTier      string `gorm:"size:32" json:"service_tier,omitempty"`
	InputMedia       *bool  `               json:"input_media,omitempty"`
	InputVideo       *bool  `               json:"input_video,omitempty"`
	OutputAudio      *bool  `               json:"output_audio,omitempty"`
}

func (c UsageContext) PriceConditionMatches(condition PriceCondition) bool {
	return c.priceConditionMatches(condition, false)
}

func (c UsageContext) priceConditionMatches(
	condition PriceCondition,
	fuzzyResolution bool,
) bool {
	resolutionMatches := false
	for _, resolution := range c.priceResolutionCandidates() {
		if resolutionConditionValueMatches(condition.Resolution, resolution) {
			resolutionMatches = true
			break
		}
	}

	if !resolutionMatches && fuzzyResolution {
		for _, resolution := range c.priceResolutionCandidates() {
			if fuzzyResolutionValueMatches(condition.Resolution, resolution) {
				resolutionMatches = true
				break
			}
		}
	}

	if !resolutionMatches {
		return false
	}

	if !qualityConditionValueMatches(condition.Quality, c.Quality) {
		return false
	}

	if condition.InputMedia != nil {
		if c.InputMedia == nil || *c.InputMedia != *condition.InputMedia {
			return false
		}
	}

	if condition.InputVideo != nil {
		if c.InputVideo == nil || *c.InputVideo != *condition.InputVideo {
			return false
		}
	}

	if condition.OutputAudio != nil {
		if c.OutputAudio == nil || *c.OutputAudio != *condition.OutputAudio {
			return false
		}
	}

	return true
}

func (c UsageContext) WithFallback(fallback UsageContext) UsageContext {
	if c.ServiceTier == "" {
		c.ServiceTier = fallback.ServiceTier
	}

	if c.Resolution == "" {
		c.Resolution = fallback.Resolution
	}

	if c.NativeResolution == "" {
		c.NativeResolution = fallback.NativeResolution
	}

	if c.Quality == "" {
		c.Quality = fallback.Quality
	}

	if c.InputMedia == nil {
		c.InputMedia = fallback.InputMedia
	}

	if c.InputVideo == nil {
		c.InputVideo = fallback.InputVideo
	}

	if c.OutputAudio == nil {
		c.OutputAudio = fallback.OutputAudio
	}

	return c
}

func (c UsageContext) priceResolutionCandidates() []string {
	if c.NativeResolution == "" {
		return []string{c.Resolution}
	}

	if c.Resolution == "" || c.Resolution == c.NativeResolution {
		return []string{c.NativeResolution}
	}

	return []string{c.NativeResolution, c.Resolution}
}

func (c UsageContext) protocolResolutionExactlyMatches(condition PriceCondition) bool {
	if c.Resolution == "" {
		return false
	}

	if len(normalizeResolutionConditionValues(condition.Resolution)) == 0 {
		return false
	}

	return resolutionConditionValueMatches(condition.Resolution, c.Resolution)
}

type Amount struct {
	InputAmount         float64 `json:"input_amount,omitempty"`
	ImageInputAmount    float64 `json:"image_input_amount,omitempty"`
	AudioInputAmount    float64 `json:"audio_input_amount,omitempty"`
	VideoInputAmount    float64 `json:"video_input_amount,omitempty"`
	OutputAmount        float64 `json:"output_amount,omitempty"`
	ImageOutputAmount   float64 `json:"image_output_amount,omitempty"`
	AudioOutputAmount   float64 `json:"audio_output_amount,omitempty"`
	CachedAmount        float64 `json:"cached_amount,omitempty"`
	CacheCreationAmount float64 `json:"cache_creation_amount,omitempty"`
	WebSearchAmount     float64 `json:"web_search_amount,omitempty"`
	UsedAmount          float64 `json:"used_amount,omitempty"`
}

func (a *Amount) Add(other Amount) {
	a.InputAmount = decimal.NewFromFloat(a.InputAmount).
		Add(decimal.NewFromFloat(other.InputAmount)).
		InexactFloat64()
	a.ImageInputAmount = decimal.NewFromFloat(a.ImageInputAmount).
		Add(decimal.NewFromFloat(other.ImageInputAmount)).
		InexactFloat64()
	a.AudioInputAmount = decimal.NewFromFloat(a.AudioInputAmount).
		Add(decimal.NewFromFloat(other.AudioInputAmount)).
		InexactFloat64()
	a.VideoInputAmount = decimal.NewFromFloat(a.VideoInputAmount).
		Add(decimal.NewFromFloat(other.VideoInputAmount)).
		InexactFloat64()
	a.OutputAmount = decimal.NewFromFloat(a.OutputAmount).
		Add(decimal.NewFromFloat(other.OutputAmount)).
		InexactFloat64()
	a.ImageOutputAmount = decimal.NewFromFloat(a.ImageOutputAmount).
		Add(decimal.NewFromFloat(other.ImageOutputAmount)).
		InexactFloat64()
	a.AudioOutputAmount = decimal.NewFromFloat(a.AudioOutputAmount).
		Add(decimal.NewFromFloat(other.AudioOutputAmount)).
		InexactFloat64()
	a.CachedAmount = decimal.NewFromFloat(a.CachedAmount).
		Add(decimal.NewFromFloat(other.CachedAmount)).
		InexactFloat64()
	a.CacheCreationAmount = decimal.NewFromFloat(a.CacheCreationAmount).
		Add(decimal.NewFromFloat(other.CacheCreationAmount)).
		InexactFloat64()
	a.WebSearchAmount = decimal.NewFromFloat(a.WebSearchAmount).
		Add(decimal.NewFromFloat(other.WebSearchAmount)).
		InexactFloat64()
	a.UsedAmount = decimal.NewFromFloat(a.UsedAmount).
		Add(decimal.NewFromFloat(other.UsedAmount)).
		InexactFloat64()
}
