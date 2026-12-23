# Goal: add a node, and the checks catch a bad citation

An author adds a node to an area and cites a symbol that is not there. The
test says which file and which name, before anything is drawn.

## Script: viewer

    look
    type "go test ./tools/graphview/"
