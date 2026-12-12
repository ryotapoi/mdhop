package core

import "github.com/ryotapoi/mdhop/internal/mutation"

var startMutationRecord = mutation.StartMutationRecord
var readMutationRecord = mutation.ReadInterruptedMutation

type testMutationWriter struct {
	indexFiles *indexFileMatcher
	close      func()
}

func (w *testMutationWriter) Close() { w.close() }

func holdMutationWriter(vault string, locations ...Locations) (*testMutationWriter, error) {
	started := make(chan *testMutationWriter)
	release := make(chan struct{})
	completed := make(chan error, 1)
	go func() {
		_, err := withIndexMutation(vault, selectedLocations(locations), "", false, func(writer *IndexOperations) (struct{}, error) {
			started <- &testMutationWriter{indexFiles: writer.indexFiles, close: func() { close(release); <-completed }}
			<-release
			return struct{}{}, nil
		})
		completed <- err
	}()
	select {
	case writer := <-started:
		return writer, nil
	case err := <-completed:
		return nil, err
	}
}
