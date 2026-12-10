#!/usr/bin/env xsh
# Run from any directory; no arguments are required.
func check {status |
    if [eq status 0] {id 0} else {exit status}
}
cd $XSH_SCRIPT_DIR
# Install the executable into the user local bin directory.
xsh build.xsh
check [last-exit-code]
mkdir -p "$HOME/.local/bin"
check [last-exit-code]
install -m 755 datatree "$HOME/.local/bin/datatree"
check [last-exit-code]
install -m 755 lance_helper/target/release/datatree-lance-helper "$HOME/.local/bin/datatree-lance-helper"
exit [last-exit-code]
