# Releasing git-cow.
#
#   make release       releases GitHub's main, then install-tests its formula
#   make push-formula  publishes the formula that passed to the Homebrew tap
#
# A release is never built in a working checkout, where uncommitted, untracked
# or ignored files would ship in it unseen. `make release` clones main into
# release/src and runs the build there. Everything a release keeps is in
# release/, which git ignores.
.PHONY: release release-build push-formula release-tree-check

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
	@! brew list --formula git-cow >/dev/null 2>&1 || { echo "release: git-cow is installed, which the install test would collide with; brew uninstall git-cow, then run make release again"; exit 1; }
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

# Runs in release/src, called by release. Everything that can refuse does so
# before the tag is pushed. A tag already on this commit is left as it is, so a
# release stopped after tagging can be run again.
release-build: release-tree-check
	go build -o git-cow .
	@v=$$(./git-cow version); v=$${v#git-cow }; \
	tagged=$$(git ls-remote origin "refs/tags/v$$v" | cut -f1); \
	test -z "$$tagged" || test "$$tagged" = "$$(git rev-parse HEAD)" || { echo "release: v$$v is already released; raise the version in main.go, commit, push, then run make release again"; exit 1; }
	./test.sh
	@# The tarball needs a public repo.
	@curl -fsS -o /dev/null $(HOMEPAGE) || { echo "release: $(HOMEPAGE) isn't public, so Homebrew couldn't download the release"; exit 1; }
	@git ls-remote $(TAP) >/dev/null || { echo "release: can't reach the tap, $(TAP)"; exit 1; }
	@set -e; v=$$(./git-cow version); v=$${v#git-cow }; \
	tagged=$$(git ls-remote origin "refs/tags/v$$v" | cut -f1); \
	if [ -z "$$tagged" ]; then git tag "v$$v"; git push -q origin "v$$v"; fi; \
	url=$(HOMEPAGE)/archive/refs/tags/v$$v.tar.gz; \
	curl -fsSL --retry 5 --retry-all-errors "$$url" -o "$(RELEASE)/source.tar.gz"; \
	sha=$$(shasum -a 256 "$(RELEASE)/source.tar.gz" | cut -d' ' -f1); \
	sed -e "s|@HOMEPAGE@|$(HOMEPAGE)|g" -e "s|@URL@|$$url|" -e "s|@SHA256@|$$sha|" \
		homebrew/git-cow.rb.in > "$(FORMULA).untested"
	@# The install test: the real formula, from a local tap that is removed
	@# again, with what it installed, however the test ends.
	@set -e; export HOMEBREW_NO_AUTO_UPDATE=1; \
	! brew tap | grep -qx $(TEST_TAP) || brew untap $(TEST_TAP); \
	trap 'brew uninstall $(TEST_TAP)/git-cow >/dev/null 2>&1 || true; brew untap $(TEST_TAP)' EXIT; \
	brew tap-new --no-git $(TEST_TAP) >/dev/null; \
	tap=$$(brew --repository $(TEST_TAP)); \
	cp "$(FORMULA).untested" "$$tap/Formula/git-cow.rb"; \
	brew install --build-from-source $(TEST_TAP)/git-cow; \
	brew test $(TEST_TAP)/git-cow
	@mv "$(FORMULA).untested" "$(FORMULA)"
	@echo "Tagged and install-tested. Publish the formula with: make push-formula"

# Publishes the formula `make release` install-tested: nothing else does. It
# never lists an older version over a newer one.
push-formula:
	@test -f "$(FORMULA)" || { echo "push-formula: no install-tested formula in $(RELEASE); run make release"; exit 1; }
	@test ! -L "$(RELEASE)" || { echo "push-formula: $(RELEASE) is a symlink"; exit 1; }
	@$(call remove-clone,$(TAPDIR),$(TAP))
	git clone -q $(TAP) "$(TAPDIR)"
	@set -e; \
	git -C "$(TAPDIR)" rev-parse -q --verify HEAD >/dev/null || git -C "$(TAPDIR)" symbolic-ref HEAD refs/heads/main; \
	version() { sed -n 's|^  url ".*/tags/v\(.*\)\.tar\.gz"$$|\1|p' "$$1"; }; \
	new=$$(version "$(FORMULA)"); listed=; \
	if [ -f "$(TAPDIR)/Formula/git-cow.rb" ]; then listed=$$(version "$(TAPDIR)/Formula/git-cow.rb"); fi; \
	if [ "$$(printf '%s\n%s\n' "$$listed" "$$new" | sort -V | tail -1)" != "$$new" ]; then \
		echo "push-formula: the tap lists $$listed, which is newer than $$new"; exit 1; \
	fi; \
	mkdir -p "$(TAPDIR)/Formula"; \
	cp "$(FORMULA)" "$(TAPDIR)/Formula/git-cow.rb"; \
	git -C "$(TAPDIR)" add Formula/git-cow.rb; \
	git -C "$(TAPDIR)" diff --cached --quiet || git -C "$(TAPDIR)" commit -qm "git-cow v$$new"; \
	git -C "$(TAPDIR)" push -q -u origin HEAD
	@echo "Published. Install with: brew install lsl/tap/git-cow"
	@echo
	@echo "Before the next release:"
	@echo "  1. raise the version in main.go, commit and push"
	@echo "  2. brew uninstall git-cow, if you installed it (the install test would collide with it)"
