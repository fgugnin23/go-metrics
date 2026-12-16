package models

const (
	Counter = "counter"
	Gauge   = "gauge"
)

// NOTE: Не усложняем пример, вводя иерархическую вложенность структур.
// Органичиваясь плоской моделью.
// Delta и Value объявлены через указатели,
// что бы отличать значение "0", от не заданного значения
// и соответственно не кодировать в структуру.
type Metrics struct {
	ID    string   `json:"id"`
	MType string   `json:"type"`
	Delta *int64   `json:"delta,omitempty"`
	Value *float64 `json:"value,omitempty"`
	Hash  string   `json:"hash,omitempty"`
}

func ValidateMetricKey(metricType, name string) error {
	if metricType != Gauge && metricType != Counter {
		return ErrInvalidMetricType
	}
	if name == "" {
		return ErrInvalidMetricName
	}
	return nil
}

func (metric Metrics) ValidateUpdate() error {
	if err := ValidateMetricKey(metric.MType, metric.ID); err != nil {
		return err
	}
	if (metric.MType == Gauge && metric.Value == nil) || (metric.MType == Counter && metric.Delta == nil) {
		return ErrInvalidMetricValue
	}
	return nil
}

func (metric Metrics) NormalizeUpdate() (Metrics, error) {
	if err := metric.ValidateUpdate(); err != nil {
		return Metrics{}, err
	}
	metric.Hash = ""
	if metric.MType == Gauge {
		metric.Delta = nil
	} else {
		metric.Value = nil
	}
	return metric, nil
}
