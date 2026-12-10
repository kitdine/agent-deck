package quota

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// antigravityStatusLineV1 represents the agy 1.5.21 StatusLineData shape.
// Native account, plan, pool and allowance values need separate evidence.
type antigravityStatusLineV1 struct {
	windows        []Observation
	conversationID string
	email          string
	maskedEmail    string
	planTier       string
	plan           planField
}

var errAntigravityStatusLineShape = errors.New("invalid Antigravity status-line shape")

func parseAntigravityStatusLineV1(raw []byte, at time.Time) (antigravityStatusLineV1, error) {
	var frame antigravityStatusLineV1
	if len(raw) > MaxStatusLinePayloadBytes || !utf8.Valid(raw) {
		return frame, errAntigravityStatusLineShape
	}
	fields, err := orderedAntigravityObject(raw)
	if err != nil {
		return frame, err
	}
	for _, field := range fields {
		switch field.name {
		case "conversation_id":
			frame.conversationID = jsonString(field.value)
		case "email":
			if email, _, masked, ok := maskedIdentityEmail(jsonString(field.value)); ok {
				frame.email, frame.maskedEmail = email, masked
			}
		case "plan_tier":
			frame.planTier = jsonString(field.value)
		case "quota":
			buckets, err := orderedAntigravityObject(field.value)
			if err != nil {
				return antigravityStatusLineV1{}, err
			}
			for order, bucket := range buckets {
				if window, ok := antigravityBucketV1(bucket, at.UTC(), order); ok {
					frame.windows = append(frame.windows, window)
				}
			}
		}
	}
	if frame.planTier != "" {
		_, local, _, _ := maskedIdentityEmail(frame.email)
		frame.plan = sanitizeAntigravityPlan(frame.planTier, newIdentityForbiddenSet(local, frame.email))
	}
	return frame, nil
}

func antigravityBucketV1(bucket antigravityJSONField, at time.Time, order int) (Observation, bool) {
	var fields map[string]json.RawMessage
	if bucket.name == "" || json.Unmarshal(bucket.value, &fields) != nil || fields == nil {
		return Observation{}, false
	}
	sum := sha256.Sum256([]byte(bucket.name))
	w := Observation{
		Client: ClientAntigravity, Source: SourceAntigravityStatusLine, ObservedAt: at,
		WindowKey: "agy:" + hex.EncodeToString(sum[:]), VendorOrder: order, Label: "Quota window",
		WindowMinutesReason: ReasonNotReported,
	}
	if label, minutes, ok := antigravityBucketName(bucket.name); ok {
		w.Label, w.WindowMinutes, w.WindowMinutesReason = label, minutes, ""
	}
	if raw := fields["disabled"]; raw != nil {
		var disabled *bool
		if json.Unmarshal(raw, &disabled) != nil || disabled == nil {
			return Observation{}, false
		}
		if *disabled {
			w.Disabled = true
			return w, true
		}
	}
	var fraction *float64
	if json.Unmarshal(fields["remaining_fraction"], &fraction) == nil && fraction != nil &&
		!math.IsNaN(*fraction) && *fraction >= 0 && *fraction <= 1 {
		w.UsedPercent, w.UsedPercentKnown = (1-*fraction)*100, true
	}
	w.RemainingAmount = antigravityNonnegativeInt(fields["remaining_amount"])
	// agy reports a window nothing has drawn from yet as the Unix epoch with zero
	// seconds remaining. That is an absent reset, not one that is due now.
	if reset, err := time.Parse(time.RFC3339Nano, jsonString(fields["reset_time"])); err == nil &&
		reset.UTC().Year() >= 1 && reset.UTC().Year() <= 9999 {
		if reset.Unix() > 0 {
			w.ResetsAt = reset.UTC()
		}
	} else if seconds := antigravityNonnegativeInt(fields["reset_in_seconds"]); seconds != nil &&
		*seconds > 0 && *seconds <= math.MaxInt64/int64(time.Second) {
		reset := at.Add(time.Duration(*seconds) * time.Second)
		if reset.Year() <= 9999 {
			w.ResetsAt = reset
		}
	}
	return w, true
}

// antigravityBucketName reads the pool and span from the bucket names agy
// 1.5.26 sends: gemini-5h, gemini-weekly, 3p-5h and 3p-weekly. The label is a
// fixed name for a known pool, never the native key. Any other name keeps the
// generic label and an unreported span.
func antigravityBucketName(name string) (label string, minutes int, ok bool) {
	cut := strings.LastIndexByte(name, '-')
	if cut <= 0 {
		return "", 0, false
	}
	switch name[:cut] {
	case "gemini":
		label = "Gemini"
	case "3p":
		label = "Claude and GPT"
	default:
		return "", 0, false
	}
	switch name[cut+1:] {
	case "5h":
		minutes = 5 * 60
	case "weekly":
		minutes = 7 * 24 * 60
	default:
		return "", 0, false
	}
	return label, minutes, true
}

func antigravityNonnegativeInt(raw json.RawMessage) *int64 {
	var n *int64
	if json.Unmarshal(raw, &n) != nil || n == nil || *n < 0 {
		return nil
	}
	return n
}

func jsonString(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

type antigravityJSONField struct {
	name  string
	value json.RawMessage
}

// Preserve the native bucket order and reject duplicate keys anywhere in the
// input, including fields we do not consume.
func orderedAntigravityObject(raw []byte) ([]antigravityJSONField, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errAntigravityStatusLineShape
	}
	var fields []antigravityJSONField
	if err := walkAntigravityJSON(dec, token, 1, func(name string, from, to int64) {
		value := bytes.TrimLeft(raw[from:to], " \t\r\n:")
		fields = append(fields, antigravityJSONField{name: name, value: value})
	}); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errAntigravityStatusLineShape
	}
	return fields, nil
}

func walkAntigravityJSON(dec *json.Decoder, token json.Token, depth int, field func(string, int64, int64)) error {
	delim, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	if depth > 64 || delim != '{' && delim != '[' {
		return errAntigravityStatusLineShape
	}
	seen := make(map[string]struct{})
	for dec.More() {
		var name string
		if delim == '{' {
			key, err := dec.Token()
			var ok bool
			name, ok = key.(string)
			if err != nil || !ok {
				return errAntigravityStatusLineShape
			}
			if _, duplicate := seen[name]; duplicate {
				return errAntigravityStatusLineShape
			}
			seen[name] = struct{}{}
		}
		from := dec.InputOffset()
		value, err := dec.Token()
		if err != nil || walkAntigravityJSON(dec, value, depth+1, nil) != nil {
			return errAntigravityStatusLineShape
		}
		if field != nil {
			field(name, from, dec.InputOffset())
		}
	}
	if _, err := dec.Token(); err != nil {
		return errAntigravityStatusLineShape
	}
	return nil
}
