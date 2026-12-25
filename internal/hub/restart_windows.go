package hub

import "errors"

func restart() error { return errors.New("not possible on Windows") }
