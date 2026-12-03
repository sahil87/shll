# Brew verification — throwaway container (intake §0)

Run 2026-12-02 in a disposable Docker container (`homebrew/brew:latest`, non-root `linuxbrew`, `brew update` → **Homebrew 7.0.19**) on the dev machine. The real `sahil87/tap` was tapped (HEAD `20c9d7c`, shll 0.2.1); `depends_on` lines were added to the **local tap clone's** `Formula/shll.rb` only — nothing published. `HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_FROM_API=1` throughout. The 6.0.4 floor was not tested (see "Version coverage").

## Results

| # | Scenario | Result |
|---|----------|--------|
| 0 | `brew install sahil87/tap/hop`, nothing trusted | **Succeeds** and auto-records trust for `sahil87/tap/hop` — brew 7.x `Trust.trust_fully_qualified_items!` trusts *named* fully-qualified install/upgrade targets. |
| 1 | `shll.rb` + 7 `depends_on`; only `shll` trusted (today's `install.sh` `trust_shll()`); `brew install sahil87/tap/shll` | **REFUSED, exit 1, nothing installed**: `Error: Refusing to load formula sahil87/tap/hexokit from untrusted tap sahil87/tap. Run 'brew trust --formula sahil87/tap/hexokit' or 'brew trust sahil87/tap' to trust it.` Dependencies are NOT auto-trusted. |
| 2 | Same, after `brew trust --formula sahil87/tap/<f>` for all 7 | **Succeeds** — installs the full suite (+ tmux etc.); `brew uses --installed gig` → `shll`. |
| 3 | Remove `gig` out-of-band (`--ignore-dependencies`), shll current | `brew upgrade sahil87/tap/shll` → "already installed", gig **still missing**; `brew install sahil87/tap/shll` → "already installed and up-to-date", gig **still missing**; `brew missing` reports `shll: sahil87/tap/gig`; `brew install sahil87/tap/gig` **repairs**. |
| 4a | `brew uninstall sahil87/tap/tu` with shll installed | **REFUSED, exit 1**: `Refusing to uninstall …/tu/0.12.4 because it is required by shll, which is currently installed.` |
| 4b | Single call `brew uninstall hop tu idea wt gig fab-kit hexokit shll` (shll LAST in argv) | **Succeeds, exit 0**, all removed — brew orders dependents itself. |
| 5 | Existing subset user (shll + hexokit installed; only those two trusted) on an OLD shll binary; new formula adds `depends_on` (+ `revision 1`); `brew upgrade sahil87/tap/shll` | **REFUSED, exit 1**: `Refusing to load formula sahil87/tap/fab-kit from untrusted tap`. shll stays at the old version → the user is stuck on a binary without the fix. |
| 5b | Same after trusting all 7 | **Succeeds** — upgrades shll and installs the 6 missing suite tools. |
| 6 | `brew info --json=v2 sahil87/tap/shll` and `brew deps --direct sahil87/tap/shll` with all deps UNTRUSTED | **Both succeed** — `.formulae[0].dependencies` = `["sahil87/tap/hexokit","sahil87/tap/fab-kit","sahil87/tap/gig","sahil87/tap/wt","sahil87/tap/idea","sahil87/tap/tu","sahil87/tap/hop"]`. Reading the formula's deps does not load (or need trust for) the dependency formulas. |

## Design consequences

1. **Trust before install/upgrade is mandatory** (tests 1, 5). Per-formula `brew trust --formula` for every tap dependency, never `--tap`.
2. **Derive the trust list from the latest formula, not the running binary's `Roster`** (tests 5, 6). The running binary performs the self-upgrade; if it trusted only its own `Roster`, every future roster addition (new tool → new `depends_on` in the new formula) would re-trigger test 5's refusal. After `brew update`, `brew info --json=v2 sahil87/tap/shll` returns the NEW formula's `dependencies`; trusting every `sahil87/tap/`-prefixed entry is forward-compatible.
3. **Two-release rollout is required** (test 5). The OLD binary runs the self-upgrade, so the trust step must already be in a released shll **before** the release whose formula first carries `depends_on`. "Ship together" does not work. Users who jump straight across both releases hit test 5; recovery = re-run the one-liner (`install.sh` is served fresh and trusts the formula's deps before upgrading shll) or follow brew's own `brew trust …` hint.
4. **Repair = per-formula `brew install` of missing roster tools** (test 3) — exactly `shll install`'s existing missing-tool loop. `brew upgrade shll` is not a repair path.
5. **Uninstall = one `brew uninstall` call naming shll + every installed brew-managed formula** (test 4b); per-tool uninstall is refused by brew (test 4a).

## Version coverage

Verified on Homebrew 7.0.19 only. The fix is version-safe regardless: it adds only `brew trust --formula` calls behind the existing capability probe (`brew trust --help`), which pre-6.0 brews skip and 6.0+ brews support.
