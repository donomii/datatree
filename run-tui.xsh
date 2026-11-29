#!/usr/bin/env xsh
# Run Datatree in terminal user interface mode from any directory.
func checked {command ... |
    eval command
    if [eq [last-exit-code] 0] {
        id 0
    } else {
        exit [last-exit-code]
    }
}
cd $XSH_SCRIPT_DIR
checked xsh build.xsh
checked ./datatree -tui
