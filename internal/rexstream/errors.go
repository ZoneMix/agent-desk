package rexstream

import "errors"

var errNoBlocks = errors.New("rexstream: no block IDs (an empty list would mean every block in the session)")
