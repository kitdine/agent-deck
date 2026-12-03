package quota

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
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
	if reset, err := time.Parse(time.RFC3339Nano, jsonString(fields["reset_time"])); err == nil &&
		reset.UTC().Year() >= 1 && reset.UTC().Year() <= 9999 {
		w.ResetsAt = reset.UTC()
	} else if seconds := antigravityNonnegativeInt(fields["reset_in_seconds"]); seconds != nil &&
		*seconds <= math.MaxInt64/int64(time.Second) {
		reset := at.Add(time.Duration(*seconds) * time.Second)
		if reset.Year() <= 9999 {
			w.ResetsAt = reset
		}
	}
	return w, true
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
