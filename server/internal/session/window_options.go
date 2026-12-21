package session

import "github.com/rvabraham/spot/server/sdk/apitypes"

type WindowOption interface {
	applyWindow(*windowConfig) error
}

type windowConfig struct {
	label apitypes.Label
	focus bool
}

type windowOptionFunc func(*windowConfig) error

func (f windowOptionFunc) applyWindow(config *windowConfig) error {
	return f(config)
}

func WithLabel(label apitypes.Label) WindowOption {
	return windowOptionFunc(func(config *windowConfig) error {
		normalized, err := normalizeLabel(label)
		if err != nil {
			return err
		}
		if !normalized.IsZero() {
			config.label = normalized
		}
		return nil
	})
}

func WithWindowFocus(focus bool) WindowOption {
	return windowOptionFunc(func(config *windowConfig) error {
		config.focus = focus
		return nil
	})
}

func applyWindowOptions(id apitypes.WindowID, options ...WindowOption) (windowConfig, error) {
	config := windowConfig{label: defaultWindowLabel(id), focus: true}
	for _, option := range options {
		if option == nil {
			continue
		}
		if err := option.applyWindow(&config); err != nil {
			return windowConfig{}, err
		}
	}
	return config, nil
}
