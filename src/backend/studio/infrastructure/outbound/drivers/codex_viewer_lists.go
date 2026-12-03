package drivers

import "encoding/json"

// A room terminal may paginate the native catalog, but can only see its bound
// thread and section. Keep the provider's pagination and unknown envelope fields.
func scopeViewerList(raw []byte, method, thread string) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	if envelope["error"] != nil {
		return raw, nil
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(envelope["result"], &result); err != nil {
		return nil, err
	}
	visible := []json.RawMessage{}
	if method == "threadSection/list" {
		var current struct {
			ID      string
			Section json.RawMessage
		}
		if err := json.Unmarshal(result["thread"], &current); err != nil {
			return nil, err
		}
		if current.ID == thread && len(current.Section) > 0 && string(current.Section) != "null" {
			visible = append(visible, current.Section)
		}
		result = map[string]json.RawMessage{"nextCursor": json.RawMessage("null")}
	} else {
		var rows []json.RawMessage
		if err := json.Unmarshal(result["data"], &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			var id string
			if method == "thread/loaded/list" {
				if err := json.Unmarshal(row, &id); err != nil {
					return nil, err
				}
			} else {
				var entry struct{ ID string }
				if err := json.Unmarshal(row, &entry); err != nil {
					return nil, err
				}
				id = entry.ID
			}
			if id == thread {
				visible = append(visible, row)
				result["nextCursor"] = json.RawMessage("null")
				if _, ok := result["backwardsCursor"]; ok {
					result["backwardsCursor"] = json.RawMessage("null")
				}
				break
			}
		}
	}
	result["data"], _ = json.Marshal(visible)
	envelope["result"], _ = json.Marshal(result)
	return json.Marshal(envelope)
}
