# Releasing git-cow.
#
#   make release       builds GitHub's main and install-tests its formula
#   make push-formula  publishes the formula that passed to the Homebrew tap
#
# Nothing is typed, bumped or tagged. A release is a commit on main, and its
# version is that commit's UTC time and hash, 20261229.093338-c64aea8, which
# 'git cow version' prints however it was installed (internal/cow/version.go).
#
# A release is never built in a working checkout, where uncommitted, untracked
# or ignored files would ship in it unseen. `make release` clones main into
# release/src and runs the build there. Everything a release keeps is in
# release/, which git ignores.
.PHONY: release release-build release-tree-check formula install-test push-formula

SOURCE ?= git@github.com:lsl/git-cow
TAP ?= git@github.com:lsl/homebrew-tap
HOMEPAGE := https://github.com/lsl/git-cow
RELEASE ?= $(CURDIR)/release
SRC = $(RELEASE)/src
TAPDIR = $(RELEASE)/tap
# The formula is git-cow.rb.untested until the install test passes, so
# push-formula can't publish one that never installed.
FORMULA = $(RELEASE)/git-cow.rb
TEST_TAP := git-cow-release/test

COMMIT = $(shell git rev-parse HEAD)
VERSION = $(shell TZ=UTC git log -1 --format=%cd --date=format-local:%Y%m%d.%H%M%S)-$(shell git rev-parse HEAD | cut -c1-7)

# Go looks for go.work in parent folders, and release/src's parent is the
# checkout: an uncommitted one there would reach into the release.
export GOWORK := off

# Deletes $(1), a clone of $(2) that an earlier run left, and refuses to delete
# anything else: it must be a real folder, not this checkout, the top of its own
# repo (git -C looks upward, so a plain folder in here would pass as the
# checkout) and a clone of $(2). git's objects are read-only, so it is made
# writable first.
define remove-clone
test ! -L "$(1)" && test ! -e "$(1)" || { \
	test ! -L "$(1)" && dir=$$(cd "$(1)" && pwd -P) && \
	test "$$dir" != "$$(git rev-parse --show-toplevel)" && \
	test "$$(git -C "$$dir" rev-parse --show-toplevel 2>/dev/null)" = "$$dir" && \
	test "$$(git -C "$$dir" config --get remote.origin.url)" = "$(2)" || \
		{ echo "$(1) isn't a clone of $(2) that a release left; move it out of the way"; exit 1; }; \
	chmod -R u+w "$$dir" && rm -r "$$dir"; }
endef

# Refuses unless main here is main on GitHub, so the release is what this
# checkout says it is and that commit is already pushed.
release:
	@local=$$(git rev-parse --verify -q refs/heads/main) || { echo "release: this checkout has no main branch"; exit 1; }; \
	remote=$$(git ls-remote $(SOURCE) refs/heads/main | cut -f1); \
	test -n "$$remote" || { echo "release: $(SOURCE) has no main branch, or can't be reached"; exit 1; }; \
	test "$$local" = "$$remote" || { echo "release: main here and main on $(SOURCE) differ; push or pull until they match"; exit 1; }
	@test ! -L "$(RELEASE)" || { echo "release: $(RELEASE) is a symlink"; exit 1; }
	@$(call remove-clone,$(SRC),$(SOURCE))
	@mkdir -p "$(RELEASE)"
	@test ! -e "$(FORMULA)" || rm "$(FORMULA)"
	git clone -q --depth 1 --branch main $(SOURCE) "$(SRC)"
	@test "$$(git -C "$(SRC)" rev-parse HEAD)" = "$$(git rev-parse refs/heads/main)" || { echo "release: main on $(SOURCE) moved while cloning; run make release again"; exit 1; }
	$(MAKE) -C "$(SRC)" release-build RELEASE="$(RELEASE)"

# This is release/src and it holds the commit and nothing else: no change, no
# untracked file, no ignored file.
release-tree-check:
	@test "$$(git rev-parse --show-toplevel)" = "$$(cd "$(SRC)" 2>/dev/null && pwd -P)" || { echo "a release builds only in $(SRC), the clone make release makes; run make release"; exit 1; }
	@test -z "$$(git status --porcelain --ignored --untracked-files=all)" || { echo "$(SRC) holds files that aren't the commit's; run make release, which clones it afresh:"; git status --porcelain --ignored --untracked-files=all; exit 1; }

# Runs in release/src, called by release. Publishes nothing.
release-build: release-tree-check
	go build -o git-cow .
	@test "$$(./git-cow version)" = "git-cow $(VERSION)" || { echo "release: the build calls itself $$(./git-cow version), not git-cow $(VERSION)"; exit 1; }
	./test.sh
	$(MAKE) formula
	$(MAKE) install-test
	@mv "$(FORMULA).untested" "$(FORMULA)"
	@echo "$(VERSION) is built and install-tested. Publish it with: make push-formula"

# Writes the formula for this commit, from GitHub's tarball of it.
formula:
	@set -e; url=$(HOMEPAGE)/archive/$(COMMIT).tar.gz; \
	curl -fsSL --retry 5 --retry-all-errors "$$url" -o "$(RELEASE)/source.tar.gz" || { echo "release: can't download $$url; is the repo public?"; exit 1; }; \
	sha=$$(shasum -a 256 "$(RELEASE)/source.tar.gz" | cut -d' ' -f1); \
	sed -e "s|@HOMEPAGE@|$(HOMEPAGE)|g" -e "s|@URL@|$$url|" -e "s|@VERSION@|$(VERSION)|" -e "s|@SHA256@|$$sha|" \
		homebrew/git-cow.rb.in > "$(FORMULA).untested"

# Installs and tests the formula from a local tap, under a name of its own and
# keg-only, so a git-cow already installed is neither in the way nor touched.
# The tap and what it installed are removed however the test ends. It is trusted
# first, or in a terminal Homebrew stops to ask.
install-test:
	@set -e; export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_AUTOREMOVE=1; \
	! brew tap | grep -qx $(TEST_TAP) || brew untap --force $(TEST_TAP); \
	trap 'brew uninstall $(TEST_TAP)/git-cow-release-test >/dev/null 2>&1 || true; brew untap $(TEST_TAP)' EXIT; \
	brew tap-new --no-git $(TEST_TAP) >/dev/null; \
	tap=$$(brew --repository $(TEST_TAP)); \
	awk '{ sub(/^class GitCow </, "class GitCowReleaseTest <"); print } /^  license / { print "  keg_only \"it only tests a release\"" }' \
		"$(FORMULA).untested" > "$$tap/Formula/git-cow-release-test.rb"; \
	brew trust --formula $(TEST_TAP)/git-cow-release-test; \
	brew install --build-from-source $(TEST_TAP)/git-cow-release-test; \
	brew test $(TEST_TAP)/git-cow-release-test

# Publishes the formula `make release` install-tested: nothing else does. The
# commit it installs must come after the one the tap lists, or be it, so a stale
# release/ can't put an older one over a newer one. That is checked in this
# checkout, which has the history. The tap's first formula, 0.1.0, named a tag
# and no commit: anything may replace it.
push-formula:
	@test -f "$(FORMULA)" || { echo "push-formula: no install-tested formula in $(RELEASE); run make release"; exit 1; }
	@test ! -L "$(RELEASE)" || { echo "push-formula: $(RELEASE) is a symlink"; exit 1; }
	@$(call remove-clone,$(TAPDIR),$(TAP))
	git clone -q $(TAP) "$(TAPDIR)"
	@set -e; \
	pinned() { sed -n 's|^  url ".*/archive/\([0-9a-f]*\)\.tar\.gz"$$|\1|p' "$$1"; }; \
	listed=$$(pinned "$(TAPDIR)/Formula/git-cow.rb"); new=$$(pinned "$(FORMULA)"); \
	test -z "$$listed" || git rev-parse --verify -q "$$listed^{commit}" >/dev/null || { echo "push-formula: the tap lists $$listed, which isn't in this checkout; fetch it, then run push-formula again"; exit 1; }; \
	test -z "$$listed" || git merge-base --is-ancestor "$$listed" "$$new" || { echo "push-formula: the tap lists $$listed, which $$new doesn't come after"; exit 1; }; \
	version=$$(sed -n 's|^  version "\(.*\)"$$|\1|p' "$(FORMULA)"); \
	cp "$(FORMULA)" "$(TAPDIR)/Formula/git-cow.rb"; \
	git -C "$(TAPDIR)" add Formula/git-cow.rb; \
	git -C "$(TAPDIR)" diff --cached --quiet || git -C "$(TAPDIR)" commit -qm "git-cow $$version"; \
	git -C "$(TAPDIR)" push -q -u origin HEAD
	@echo "Published. Install with: brew install lsl/tap/git-cow"
