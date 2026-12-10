#!/bin/sh

set -eu

# Optional kubeconfig path or path list. Empty uses kubectl's normal selection.
DATATREE_KUBECONFIG="${DATATREE_KUBECONFIG:-}"
# Maximum unique entries shown at each kubernetes tree level; 0 shows all entries.
DATATREE_KUBERNETES_MAX_RESULTS="${DATATREE_KUBERNETES_MAX_RESULTS:-0}"
# Maximum bytes retained from each kubectl output stream.
DATATREE_KUBERNETES_MAX_OUTPUT_BYTES="${DATATREE_KUBERNETES_MAX_OUTPUT_BYTES:-8388608}"
# GitHub CLI executable used for pull request browsing.
DATATREE_GH="${DATATREE_GH:-gh}"
# Maximum bytes retained from each GitHub CLI output stream.
DATATREE_GITHUB_MAX_OUTPUT_BYTES="${DATATREE_GITHUB_MAX_OUTPUT_BYTES:-8388608}"
# AWS CLI executable used for profile, Resource Explorer, region, and Cloud Control browsing.
DATATREE_AWS="${DATATREE_AWS:-aws}"
# Maximum bytes retained from each AWS CLI output stream.
DATATREE_AWS_MAX_OUTPUT_BYTES="${DATATREE_AWS_MAX_OUTPUT_BYTES:-8388608}"
# macOS system_profiler executable used for local hardware and USB trees.
DATATREE_SYSTEM_PROFILER="${DATATREE_SYSTEM_PROFILER:-/usr/sbin/system_profiler}"
# Maximum bytes retained from each system_profiler output stream.
DATATREE_SYSTEM_PROFILER_MAX_OUTPUT_BYTES="${DATATREE_SYSTEM_PROFILER_MAX_OUTPUT_BYTES:-8388608}"
# Maximum time allowed for each system_profiler command.
DATATREE_SYSTEM_PROFILER_TIMEOUT="${DATATREE_SYSTEM_PROFILER_TIMEOUT:-30s}"
# Git executable used for repository browsing.
DATATREE_GIT="${DATATREE_GIT:-git}"
# Maximum rows shown in each Git repository view.
DATATREE_GIT_MAX_RESULTS="${DATATREE_GIT_MAX_RESULTS:-500}"
# Maximum bytes retained from each Git command.
DATATREE_GIT_MAX_OUTPUT_BYTES="${DATATREE_GIT_MAX_OUTPUT_BYTES:-8388608}"
export DATATREE_KUBECONFIG DATATREE_KUBERNETES_MAX_RESULTS DATATREE_KUBERNETES_MAX_OUTPUT_BYTES DATATREE_GH DATATREE_GITHUB_MAX_OUTPUT_BYTES DATATREE_AWS DATATREE_AWS_MAX_OUTPUT_BYTES DATATREE_SYSTEM_PROFILER DATATREE_SYSTEM_PROFILER_MAX_OUTPUT_BYTES DATATREE_SYSTEM_PROFILER_TIMEOUT DATATREE_GIT DATATREE_GIT_MAX_RESULTS DATATREE_GIT_MAX_OUTPUT_BYTES

# Build Datatree
./build.sh

# Run Terminal User Interface
./datatree -tui "$@"
