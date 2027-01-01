package session

func copyPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func snapshotValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return snapshotMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = snapshotValue(item)
		}
		return out
	default:
		return x
	}
}
func snapshotMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = snapshotValue(v)
	}
	return out
}
func snapshotSlots(src []slotState) []slotState {
	out := append([]slotState(nil), src...)
	for i := range out {
		out[i].Take = snapshotMap(out[i].Take)
		out[i].WAV = nil
	}
	return out
}
