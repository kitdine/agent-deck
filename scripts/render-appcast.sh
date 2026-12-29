#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
sparkle_archive=Sparkle-2.11.0.tar.xz
sparkle_url="https://github.com/sparkle-project/Sparkle/releases/download/2.11.0/$sparkle_archive"

fail() {
  echo "render-appcast: $*" >&2
  exit 1
}

# A caller may supply an already downloaded tarball. Both paths verify the pin
# before extracting the tool, so this works for offline acceptance and CI use.
prepare_sparkle_archive() {
  local directory=$1
  if [[ -n ${AGENTDECK_SPARKLE_TOOLS_ARCHIVE:-} ]]; then
    cp -- "$AGENTDECK_SPARKLE_TOOLS_ARCHIVE" "$directory/$sparkle_archive" || return 1
  else
    curl -qfsSL --proto '=https' --proto-redir '=https' "$sparkle_url" -o "$directory/$sparkle_archive" || return 1
  fi
  (cd "$directory" && shasum -a 256 -c "$root/packaging/sparkle/sparkle-tools.sha256") >&2
}

validate_appcast() {
  /usr/bin/ruby -r rexml/document -r rexml/xpath - "$@" <<'RUBY'
xml, build, bundle_build, version, minimum, notes, url, bytes, print_signature = ARGV
namespaces = { "s" => "http://www.andymatuschak.org/xml-namespaces/sparkle" }
check = ->(valid, message) { abort "render-appcast: #{message}" unless valid }

begin
  document = REXML::Document.new(File.read(xml, encoding: "UTF-8"))
  check.call(!document.doctype, "unexpected XML document type")
  items = REXML::XPath.match(document, "//item")
  item = REXML::XPath.first(document, "/rss/channel/item")
  check.call(items.length == 1 && item, "expected exactly one appcast item")
  check.call(REXML::XPath.match(document, "//s:releaseNotesLink", namespaces).empty?,
             "appcast contains an external releaseNotesLink")

  {
    "version" => [build, bundle_build],
    "shortVersionString" => [version],
    "minimumSystemVersion" => [minimum],
  }.each do |field, values|
    elements = REXML::XPath.match(item, "s:#{field}", namespaces)
    check.call(elements.length == 1 && values.all? { |value| elements.first.text == value },
               "unexpected sparkle:#{field}")
  end

  descriptions = REXML::XPath.match(item, "description", namespaces)
  description = descriptions.first
  check.call(descriptions.length == 1 &&
             REXML::XPath.first(description, "@s:format", namespaces)&.value == "markdown",
             "expected one embedded Markdown description")
  normalize = ->(text) { text.gsub(/\r\n?/, "\n").strip }
  embedded = normalize.call(description.texts.map(&:value).join)
  if notes.empty?
    check.call(!embedded.empty?, "embedded Markdown is empty")
  else
    body = normalize.call(File.read(notes, encoding: "UTF-8"))
    check.call(!body.empty? && embedded.include?(body),
               "embedded Markdown does not contain the release notes")
  end

  enclosures = REXML::XPath.match(item, "enclosure")
  check.call(enclosures.length == 1, "expected exactly one enclosure")
  enclosure = enclosures.first
  check.call(enclosure.attributes["url"] == url, "unexpected enclosure url")
  check.call(enclosure.attributes["length"] == bytes, "unexpected enclosure length")
  signature = REXML::XPath.first(enclosure, "@s:edSignature", namespaces)&.value
  check.call(signature && !signature.strip.empty?, "missing enclosure sparkle:edSignature")
  puts signature if print_signature
rescue REXML::ParseException, Errno::ENOENT, ArgumentError
  abort "render-appcast: could not read the generated appcast and release notes"
end
RUBY
}

appcast_download_prefix() {
  local tag=$1 override=${AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX:-}
  if [[ -z $override ]]; then
    [[ $tag != *-rc.* ]] || fail "public appcasts require a stable release tag"
    printf 'https://github.com/kitdine/agent-deck/releases/download/%s/\n' "$tag"
  elif [[ $override =~ ^https?://(127\.0\.0\.1|localhost|\[::1\])(:[0-9]+)?/([^[:space:]?#]*/)?$ ]]; then
    printf '%s\n' "$override"
  else
    fail "the download URL override must be a loopback prefix ending in /"
  fi
}

# Read the ZIP's own identity in both generation and verification.
read_zip_plist() {
  unzip -p "$1" AgentDeck.app/Contents/Info.plist >"$2" ||
    fail "could not read AgentDeck.app/Contents/Info.plist from the ZIP"
}

verify_appcast() {
  if [[ $# -ne 3 ]]; then
    echo "usage: render-appcast.sh --verify <tag> <zip> <appcast.xml>" >&2
    exit 2
  fi
  local tag=$1 zip=$2 xml=$3 build prefix zip_name bundle_build minimum signature
  build=$(bash "$root/scripts/macos-build-number.sh" "$tag")
  prefix=$(appcast_download_prefix "$tag")
  zip_name=${zip##*/}
  [[ -f $zip && $zip_name =~ ^[a-zA-Z0-9._-]+\.zip$ ]] || fail "expected a ZIP with a URL-safe filename"
  zip=$(cd "$(dirname "$zip")" && pwd)/$zip_name

  appcast_temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-verify-appcast.XXXXXX")
  trap 'rm -rf "$appcast_temporary"' EXIT
  read_zip_plist "$zip" "$appcast_temporary/Info.plist"
  bundle_build=$(plutil -extract CFBundleVersion raw -expect string -o - "$appcast_temporary/Info.plist")
  minimum=$(plutil -extract LSMinimumSystemVersion raw -expect string -o - "$appcast_temporary/Info.plist")
  signature=$(validate_appcast "$xml" "$build" "$bundle_build" "${tag#v}" "$minimum" "" \
    "$prefix$zip_name" "$(stat -f %z "$zip")" signature)

  prepare_sparkle_archive "$appcast_temporary" || fail "could not obtain the verified Sparkle tools"
  tar -xf "$appcast_temporary/$sparkle_archive" -C "$appcast_temporary" ./bin/sign_update
  # Sparkle treats a file named "-" as a key file if one exists in its cwd.
  if ! (
    cd "$appcast_temporary" || exit 1
    ./bin/sign_update --verify --ed-key-file - "$zip" "$signature" >/dev/null 2>&1
  ); then
    fail "Sparkle could not verify the appcast signature against the ZIP and key on stdin"
  fi
  echo "Verified Sparkle ZIP signature."
}

render_appcast() {
  if [[ $# -ne 4 ]]; then
    echo "usage: render-appcast.sh <tag> <zip> <release-notes.md> <out-dir>" >&2
    exit 2
  fi

  local tag=$1 zip=$2 notes=$3 out_dir=$4
  local build version prefix zip_name temporary archive_dir plist bundle_build minimum bytes
  build=$(bash "$root/scripts/macos-build-number.sh" "$tag")
  version=${tag#v}
  prefix=$(appcast_download_prefix "$tag")
  zip_name=${zip##*/}
  [[ -f $zip && $zip_name =~ ^[a-zA-Z0-9._-]+\.zip$ ]] || fail "expected a ZIP with a URL-safe filename"
  [[ -s $notes ]] || fail "release notes must be a nonempty Markdown file"

  temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-render-appcast.XXXXXX")
  # The EXIT trap can outlive this function's local variables under Bash 3.2.
  trap 'rm -rf "$appcast_temporary"; if [[ -n $appcast_pending ]]; then rm -f "$appcast_pending"; fi' EXIT
  appcast_temporary=$temporary
  appcast_pending=
  archive_dir="$temporary/archives"
  mkdir -p "$archive_dir" "$temporary/tools" "$temporary/home/Library/Caches"
  cp -- "$zip" "$archive_dir/$zip_name"
  cp -- "$notes" "$archive_dir/${zip_name%.zip}.md"

  plist="$temporary/Info.plist"
  read_zip_plist "$archive_dir/$zip_name" "$plist"
  bundle_build=$(plutil -extract CFBundleVersion raw -expect string -o - "$plist") ||
    fail "the ZIP must declare CFBundleVersion"
  minimum=$(plutil -extract LSMinimumSystemVersion raw -expect string -o - "$plist") ||
    fail "the ZIP must declare LSMinimumSystemVersion"
  [[ -n $minimum ]] || fail "the ZIP must declare a nonempty LSMinimumSystemVersion"
  if [[ $(plutil -extract SURequireSignedFeed raw -expect bool -o - "$plist" 2>/dev/null) == true ]]; then
    fail "the ZIP must not require a signed appcast"
  fi
  bytes=$(stat -f %z "$archive_dir/$zip_name")

  prepare_sparkle_archive "$temporary" || fail "could not obtain the verified Sparkle tools"
  tar -xf "$temporary/$sparkle_archive" -C "$temporary/tools" ./bin/generate_appcast

  # An empty working directory apart from our staged inputs also ensures
  # Sparkle interprets "-" as stdin, since it first tests for a file named "-".
  if ! (
    cd "$archive_dir" || exit 1
    HOME="$temporary/home" CFFIXED_USER_HOME="$temporary/home" TMPDIR="$temporary" PATH=/usr/bin:/bin:/usr/sbin:/sbin \
      "$temporary/tools/bin/generate_appcast" --ed-key-file - --maximum-deltas 0 \
      --embed-release-notes --download-url-prefix "$prefix" "$archive_dir" >/dev/null 2>&1
  ); then
    fail "Sparkle generation failed; check the EdDSA key on stdin and the ZIP"
  fi

  validate_appcast "$archive_dir/appcast.xml" "$build" "$bundle_build" "$version" "$minimum" \
    "$notes" "$prefix$zip_name" "$bytes"

  mkdir -p -- "$out_dir"
  [[ ! -d $out_dir/appcast.xml ]] || fail "appcast.xml is a directory"
  appcast_pending=$(mktemp "$out_dir/.appcast.XXXXXX")
  cp "$archive_dir/appcast.xml" "$appcast_pending"
  chmod 644 "$appcast_pending"
  mv -f -- "$appcast_pending" "$out_dir/appcast.xml"
  appcast_pending=
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  if [[ ${1:-} == --verify ]]; then
    shift
    verify_appcast "$@"
  else
    render_appcast "$@"
  fi
fi
