package go_subcommand

import (
	"fmt"
	"go/format"
)

type generatedGoObserver func(template, artifact string, raw, formatted []byte)

// Keep the observation attached to one generation. The same renderer and
// formatter serve both the observed and ordinary generation paths.
type generationCollector struct {
	*CollectingFileWriter
	observeGo generatedGoObserver
}

func formatGeneratedGo(writer FileWriter, template, artifact string, raw []byte) ([]byte, error) {
	formatted, err := format.Source(raw)
	if err != nil {
		return nil, fmt.Errorf("failed to format generated code for %s: %w\n%s", artifact, err, raw)
	}
	if collector, ok := writer.(*generationCollector); ok && collector.observeGo != nil {
		collector.observeGo(template, artifact, raw, formatted)
	}
	return formatted, nil
}
