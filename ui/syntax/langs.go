package syntax

import "strings"

var (
	slashes = []string{"//"}
	hash    = []string{"#"}
	cBlock  = []quote{{open: "/*", end: "*/", raw: true, multi: true}}
	double  = quote{open: `"`, end: `"`}
	single  = quote{open: `'`, end: `'`}
	back    = quote{open: "`", end: "`", raw: true, multi: true}
)

// words makes a table of keywords and of built-in names.
func words(keywords, types string) map[string]Kind {
	m := map[string]Kind{}
	for _, w := range strings.Fields(types) {
		m[w] = Type
	}
	for _, w := range strings.Fields(keywords) {
		m[w] = Keyword
	}
	return m
}

const (
	cWords = "auto break case const continue default do else enum extern for goto if inline register restrict return signed sizeof static struct switch typedef union unsigned volatile while"
	cTypes = "bool char double float int long short void size_t ssize_t ptrdiff_t intptr_t uintptr_t int8_t int16_t int32_t int64_t uint8_t uint16_t uint32_t uint64_t NULL true false nullptr"
	jWords = "async await break case catch class const continue debugger default delete do else export extends finally for from function get if import in instanceof let new of return set static super switch this throw try typeof var void while with yield"
)

// byName has the languages by a file's whole name or its extension, in
// small letters.
var byName = func() map[string]*Lang {
	m := map[string]*Lang{}
	reg := func(names string, l *Lang) {
		for _, n := range strings.Fields(names) {
			m[n] = l
		}
	}
	reg(".go", &Lang{Name: "Go", line: slashes, block: cBlock, quotes: []quote{double, single, back}, calls: true, words: words(
		"break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var",
		"any bool byte comparable complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr true false iota nil append cap clear close complex copy delete imag len make max min new panic print println real recover")})
	reg("go.mod go.work go.sum", &Lang{Name: "Go module", line: slashes, quotes: []quote{double}, words: words("module go toolchain require replace exclude retract use tool godebug", "")})
	reg(".c .h .ino .pde", &Lang{Name: "C", line: slashes, block: cBlock, quotes: []quote{double, single}, calls: true, ident: "#", words: words(
		cWords+" #include #define #undef #if #ifdef #ifndef #else #elif #endif #error #warning #pragma #line", cTypes)})
	reg(".cc .cpp .cxx .hh .hpp .hxx .cu .metal", &Lang{Name: "C++", line: slashes, block: cBlock, quotes: []quote{{open: `R"(`, end: `)"`, raw: true, multi: true}, double, single}, calls: true, ident: "#", words: words(
		cWords+" alignas alignof and catch class co_await co_return co_yield concept consteval constexpr constinit const_cast decltype delete dynamic_cast explicit export final friend mutable namespace new noexcept not operator or override private protected public reinterpret_cast requires static_assert static_cast template this thread_local throw try typeid typename using virtual #include #define #undef #if #ifdef #ifndef #else #elif #endif #error #warning #pragma #line",
		cTypes+" wchar_t char8_t char16_t char32_t std string vector")})
	reg(".cs", &Lang{Name: "C#", line: slashes, block: cBlock, quotes: []quote{{open: `"""`, end: `"""`, raw: true, multi: true}, {open: `@"`, end: `"`, raw: true, multi: true}, double, single}, calls: true, words: words(
		"abstract as async await base break case catch checked class const continue default delegate do else enum event explicit extern finally fixed for foreach get goto if implicit in init interface internal is lock namespace new operator out override params partial private protected public readonly record ref return sealed set sizeof stackalloc static struct switch this throw try typeof unchecked unsafe using var virtual volatile when where while yield",
		"bool byte char decimal double dynamic float int long nint nuint object sbyte short string uint ulong ushort void true false null")})
	reg(".java .kt .kts .gradle .groovy", &Lang{Name: "Java", line: slashes, block: cBlock, quotes: []quote{{open: `"""`, end: `"""`, multi: true}, double, single}, calls: true, ident: "@", words: words(
		"abstract as assert break case catch class companion const continue data default def do else enum extends final finally for fun goto if implements import in init instanceof interface internal is lateinit native new object open override package private protected public record return sealed static super suspend switch synchronized this throw throws transient try typealias val var volatile when while",
		"boolean byte char double float int long short void true false null String Int Long Boolean Unit Any")})
	reg(".js .mjs .cjs .jsx .ts .mts .cts .tsx .qml .gml", &Lang{Name: "JavaScript", line: slashes, block: cBlock, quotes: []quote{double, single, {open: "`", end: "`", multi: true}}, calls: true, ident: "$@#", keys: true, words: words(
		jWords+" abstract as asserts declare enum implements interface is keyof module namespace override private protected public readonly satisfies type property signal required component alias",
		"any bigint boolean never null number object string symbol undefined unknown true false NaN Infinity console document window Math JSON Object Array Promise Map Set real int bool color")})
	reg(".json .jsonc .json5 .webmanifest .geojson .ipynb .har", &Lang{Name: "JSON", line: slashes, block: cBlock, quotes: []quote{double, single}, keys: true, words: words("true false null", "")})
	reg(".py .pyi .pyw .bzl .star", &Lang{Name: "Python", line: hash, quotes: []quote{{open: `"""`, end: `"""`, multi: true}, {open: `'''`, end: `'''`, multi: true}, double, single}, calls: true, ident: "@", words: words(
		"and as assert async await break case class continue def del elif else except finally for from global if import in is lambda match nonlocal not or pass raise return try while with yield",
		"True False None self cls bool bytes dict float frozenset int list object set str tuple type len print range open super enumerate zip map filter isinstance Exception ValueError TypeError KeyError")})
	reg(".sh .bash .zsh .bashrc .profile .bash_profile .envrc", &Lang{Name: "Shell", line: hash, hashed: true, quotes: []quote{{open: `"`, end: `"`, multi: true}, {open: `'`, end: `'`, raw: true, multi: true}}, ident: "$", words: words(
		"if then else elif fi for while until do done case esac in function select time return exit break continue local export readonly declare set unset shift trap source eval exec",
		"echo printf cd test read true false")})
	reg(".ps1 .psm1 .psd1", &Lang{Name: "PowerShell", line: hash, block: []quote{{open: "<#", end: "#>", raw: true, multi: true}}, quotes: []quote{{open: `@"`, end: `"@`, raw: true, multi: true}, {open: `@'`, end: `'@`, raw: true, multi: true}, {open: `"`, end: `"`, raw: true}, {open: `'`, end: `'`, raw: true}}, fold: true, ident: "$-", words: words(
		"begin break catch class continue data do dynamicparam else elseif end enum exit filter finally for foreach from function if in param process return switch throw trap try until using while",
		"$true $false $null $_ -eq -ne -gt -ge -lt -le -like -notlike -match -notmatch -contains -in -and -or -not -is -as")})
	reg(".bat .cmd", &Lang{Name: "Batch", line: []string{"rem", "::"}, quotes: []quote{{open: `"`, end: `"`, raw: true}}, fold: true, ident: "@%", words: words(
		"call do echo else endlocal errorlevel exist exit for goto if in not pause set setlocal shift @echo", "")})
	reg(".rs", &Lang{Name: "Rust", line: slashes, block: cBlock, quotes: []quote{{open: `r#"`, end: `"#`, raw: true, multi: true}, {open: `"`, end: `"`, multi: true}}, calls: true, ident: "!", words: words(
		"as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait type unsafe use where while",
		"bool char f32 f64 i8 i16 i32 i64 i128 isize str u8 u16 u32 u64 u128 usize String Vec Option Result Some None Ok Err Box true false")})
	reg(".zig", &Lang{Name: "Zig", line: slashes, quotes: []quote{double, single}, calls: true, ident: "@", words: words(
		"align and anytype asm async await break catch comptime const continue defer else enum errdefer error export extern fn for if inline noalias opaque or orelse packed pub resume return struct suspend switch test threadlocal try union unreachable usingnamespace var volatile while",
		"bool f32 f64 i8 i16 i32 i64 isize u8 u16 u32 u64 usize void type null undefined true false")})
	reg(".swift", &Lang{Name: "Swift", line: slashes, block: cBlock, quotes: []quote{{open: `"""`, end: `"""`, multi: true}, double}, calls: true, ident: "@", words: words(
		"as associatedtype async await break case catch class continue default defer deinit do else enum extension fallthrough for func guard if import in init inout is let mutating operator override private protocol public repeat return self static struct subscript super switch throw throws try typealias var where while",
		"Any Bool Character Double Float Int String Void true false nil")})
	reg(".lua", &Lang{Name: "Lua", block: []quote{{open: "--[[", end: "]]", raw: true, multi: true}}, line: []string{"--"}, quotes: []quote{{open: "[[", end: "]]", raw: true, multi: true}, double, single}, calls: true, words: words(
		"and break do else elseif end for function goto if in local not or repeat return then until while", "true false nil self")})
	reg(".rb", &Lang{Name: "Ruby", line: hash, quotes: []quote{double, single}, calls: true, ident: "@$", words: words(
		"alias and begin break case class def do else elsif end ensure for if in module next not or redo rescue retry return self super then undef unless until when while yield require", "true false nil")})
	reg(".php", &Lang{Name: "PHP", line: []string{"//", "#"}, block: cBlock, quotes: []quote{double, single}, calls: true, ident: "$", words: words(
		"abstract and array as break case catch class clone const continue declare default do echo else elseif extends final finally fn for foreach function global goto if implements include instanceof interface match namespace new or private protected public readonly require require_once return static switch throw trait try use var while yield", "true false null bool int float string void self $this")})
	reg(".sql", &Lang{Name: "SQL", line: []string{"--"}, block: cBlock, quotes: []quote{{open: `'`, end: `'`, raw: true, multi: true}, {open: `"`, end: `"`, raw: true}}, fold: true, calls: true, words: words(
		"add all alter and as asc begin between by case check column commit constraint create cross database default delete desc distinct drop else end exists foreign from full group having if in index inner insert into is join key left like limit not null offset on or order outer pragma primary references replace returning right rollback select set table then transaction trigger union unique update using values view when where with",
		"bigint blob boolean char date datetime decimal double float int integer json jsonb numeric real serial smallint text timestamp uuid varchar true false")})
	reg(".css .scss .less", &Lang{Name: "CSS", block: cBlock, line: nil, quotes: []quote{double, single}, calls: true, ident: "-@#.", words: words(
		"@media @import @font-face @keyframes @supports @layer @container @use @include @mixin !important", "")})
	reg(".wgsl .glsl .vert .frag .comp .hlsl .shader .gdshader", &Lang{Name: "Shader", line: slashes, block: cBlock, quotes: []quote{double}, calls: true, ident: "#@", words: words(
		"break case cbuffer const continue default discard do else enable for fn if in inout let loop out override precision return struct switch uniform var varying while workgroup layout attribute #version #define #include #if #ifdef #ifndef #else #endif",
		"bool float half int uint void f32 f16 i32 u32 vec2 vec3 vec4 vec2f vec3f vec4f vec2u vec3u vec4u mat3 mat4 mat3x3f mat4x4f float2 float3 float4 float4x4 sampler sampler2D texture_2d array atomic ptr true false")})
	reg(".proto", &Lang{Name: "Protocol buffers", line: slashes, block: cBlock, quotes: []quote{double, single}, words: words(
		"enum extend extensions import map message oneof option optional package public repeated required reserved returns rpc service stream syntax", "bool bytes double fixed32 fixed64 float int32 int64 sint32 sint64 string uint32 uint64 true false")})
	reg(".tf .hcl .nix", &Lang{Name: "HCL", line: []string{"#", "//"}, block: cBlock, quotes: []quote{double}, calls: true, words: words("resource data variable output module provider terraform locals for in if let with rec inherit import", "true false null string number bool")})
	reg(".nsi .nsh", &Lang{Name: "NSIS", line: []string{";", "#"}, block: cBlock, quotes: []quote{{open: `"`, end: `"`, raw: true}, {open: `'`, end: `'`, raw: true}, {open: "`", end: "`", raw: true}}, ident: "!$.", words: words(
		"!define !include !insertmacro !macro !macroend !if !ifdef !ifndef !else !endif !finalize !uninstfinalize Section SectionEnd Function FunctionEnd Var Name OutFile InstallDir Call Goto Return Abort Quit", "")})
	reg("makefile gnumakefile .mk", &Lang{Name: "Makefile", line: hash, quotes: []quote{double, single}, ident: "$-.", words: words(
		"ifeq ifneq ifdef ifndef else endif include define endef export override .PHONY .DEFAULT_GOAL .SUFFIXES", "")})
	reg("dockerfile .dockerfile containerfile", &Lang{Name: "Dockerfile", line: hash, hashed: true, quotes: []quote{double, single}, words: words(
		"FROM AS RUN CMD LABEL EXPOSE ENV ADD COPY ENTRYPOINT VOLUME USER WORKDIR ARG ONBUILD STOPSIGNAL HEALTHCHECK SHELL", "")})
	reg("cmakelists.txt .cmake", &Lang{Name: "CMake", line: hash, quotes: []quote{double}, calls: true, fold: true, words: words(
		"if elseif else endif foreach endforeach while endwhile function endfunction macro endmacro return include set unset", "on off true false")})
	reg(".kicad_pcb .kicad_sch .kicad_sym .kicad_mod .kicad_wks .kicad_dru .lisp .el .scm .clj", &Lang{Name: "S-expressions", line: []string{";"}, quotes: []quote{double}, ident: "-", words: words("yes no true false nil", "")})
	reg(".yaml .yml", &Lang{Name: "YAML", scan: yaml, line: hash, hashed: true, quotes: []quote{double, {open: `'`, end: `'`, raw: true}}, words: words("true false null yes no on off", "")})
	reg(".toml .ini .cfg .conf .properties .env .editorconfig .gitconfig .gitmodules .desktop .service", &Lang{Name: "Settings", scan: ini, line: []string{"#", ";"}, hashed: true, quotes: []quote{{open: `"""`, end: `"""`, multi: true}, {open: `'''`, end: `'''`, raw: true, multi: true}, double, {open: `'`, end: `'`, raw: true}}, words: words("true false", "")})
	reg(".gitignore .gitattributes .dockerignore .npmignore .codeowners codeowners", &Lang{Name: "Patterns", line: hash, hashed: true})
	reg(".html .htm .xhtml .vue .svelte", &Lang{Name: "HTML", scan: markup})
	reg(".xml .svg .xsd .xsl .plist .csproj .vcxproj .props .targets .xaml .ui .qrc .iml .rss .atom .urdf .sdf .manifest", &Lang{Name: "XML", scan: markup})
	reg(".md .markdown .mdx", &Lang{Name: "Markdown", scan: markdown})
	reg(".diff .patch", &Lang{Name: "Diff", scan: diff})
	return m
}()
