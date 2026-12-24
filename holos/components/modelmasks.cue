package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// ModelMasks is what the model gateway (AgentGateway) takes out of a prompt before
// it goes to a model provider, for every project
// (numbers-are-masked-in-every-prompt, Model_Use_Within_Bounds). No project can turn
// it off. A pattern finds what looks like a number, so it also misses some, and takes
// some that are not secret (docs/project-capabilities.md).
//
// It has two parts:
//
//   - guards are the gateway's own checks, one for each kind of number, in this
//     order. They read the system prompt, the messages, the results of tools and
//     the text in the arguments of tools. The log names the kinds that masked
//     something: masked.
//   - transformation is CEL that runs before them, for the places that they do not
//     read. In the arguments of a tool it makes a number text, and puts the word of
//     its key beside it, so that the guards find it. In the fields of a request that
//     no guard reads it masks by itself, and the log does not say so.
//
// Each expression in it works on JSON as text, compact as the gateway writes it.
// What it puts there must be JSON again: a field whose expression fails is taken
// out of the request.
ModelMasks: {
	// kinds are the numbers that are masked, by name: ours, and the cluster's own
	// (#Cluster.capabilities.models.masks). An IBAN is first, since a part of one can
	// look like a card.
	let Kinds = [
		{name: "iban", rules: [{pattern: _iban}]},
		// The built-in pattern alone checks the check digit.
		{name: "card", rules: [{builtin: "creditCard"}, {pattern: _card.mastercard2}, {pattern: _card.separated}, {pattern: _words.text.card}]},
		// The gateway's built-in pattern for a social security number takes every
		// number of nine digits, such as a ZIP+4 code.
		{name: "ssn", rules: [{pattern: _ssn}, {pattern: _words.text.ssn}]},
		{name: "account", rules: [{pattern: _words.text.account}]},
		for N, P in Cluster.capabilities.models.masks {{name: N, rules: [{pattern: P}]}},
	]

	guards: [for K in Kinds {
		scope: ["systemPrompt", "messages", "toolOutput", "toolInput"]
		regex: {action: "mask", rules: K.rules}
	}]

	// masked is the kinds that masked something in a call, such as card,ssn. It is
	// CEL over the results of the guards, which are in their order.
	masked: "(" + strings.Join([for I, K in Kinds {"(guardrails[\(I)].action == \"mask\" ? [\(json.Marshal(K.name))] : [])"}], " + ") + ").join(\",\")"

	transformation: {
		messages: (_replace & {field: "messages", rules: [
			[_keyed & {word: _ssnWord, digits: _ssnDigits}, #""${1}":"${2} ${3}"${4}"#],
			[_keyed & {word: _accountWord, digits: _accountDigits}, #""${1}":"${2} ${3}"${4}"#],
			[{out: #"([^\\]":)([2-6]\d{12,18})([,}])"#}, #"${1}"${2}"${3}"#],
		]}).out
		for F in ["tools", "metadata", "stop_sequences", "context_management", "output_config", "output_format"] {
			(F): (_replace & {field: F, rules: [for P in [_iban, _card.grouped, _words.json.card, _ssn, _words.json.ssn, _words.json.account] {[{out: P}, "<masked>"]}]}).out
		}
	}

	// The patterns are in the syntax of Rust's regex crate. \x{a0}, \x{2009} and
	// \x{202f} are spaces that do not break a line.
	let Wide = #".\x{a0}\x{2009}\x{202f}"#

	// The countries that have an IBAN, so that few other codes match.
	_iban:      #"\b(?:\#(strings.Join(strings.Split(_countries, " "), "|")))\d{2}(?: ?[A-Z0-9]{4}){2,7}(?: ?[A-Z0-9]{1,3})?\b"#
	_countries: "AD AE AL AT AZ BA BE BG BH BI BR BY CH CR CY CZ DE DJ DK DO EE EG ES FI FK FO FR GB GE GI GL GR GT HN HR HU IE IL IQ IS IT JO KW KZ LB LC LI LT LU LV LY MC MD ME MK MN MR MT MU NI NL NO OM PK PL PS PT QA RO RS RU SA SC SD SE SI SK SM SO ST SV TL TN TR UA VA VG XK YE"

	_card: {
		// The built-in pattern does not know the numbers of Mastercard that begin
		// with 2, or a card with dots or wide spaces.
		mastercard2: #"\b2(?:2[2-9]\d|[3-6]\d\d|7[01]\d|720)(?:[ -]?\d{4}){3}\b"#
		separated:   #"\b(?:3[47]\d\d[\#(Wide)]\d{6}[\#(Wide)]\d{5}|[2-6]\d{3}(?:[\#(Wide)]\d{4}){3})\b"#
		grouped:     #"\b(?:3[47]\d\d[ \#(Wide)-]\d{6}[ \#(Wide)-]\d{5}|[2-6]\d{3}(?:[ \#(Wide)-]\d{4}){3})\b"#
	}
	_ssn: #"\b\d{3}-\d{2}-\d{4}\b"#

	_ssnWord:       #"ssn|itin|social[ _-]?security"#
	_ssnDigits:     #"\d{2,3}[ .-]?\d{2}[ .-]?\d{4}"#
	_accountWord:   #"account|acct|a/c|routing|aba"#
	_accountDigits: #"\d(?:[ -]?\d){7,16}"#

	// _words are the numbers that a word beside them names. In JSON as text, a
	// quote or a backslash may not stand between the two, so that a match is always
	// inside one string.
	_words: {
		for K, Between in {text: #"[\s"'`*|>\\:=#.(_-]"#, json: #"[\s'`*|>:=#.(_-]"#} {
			let Sep = #"(?:[\s_-]{0,2}(?:number|num|no|nr))?s?\#(Between){0,8}(?:is[\s:]{1,3})?"#
			(K): {
				card:    #"(?i)(?:card|visa|mastercard|amex)\#(Sep)\d(?:[ ._-]?\d){12,18}\b"#
				ssn:     #"(?i)(?:\b|_)(?:\#(_ssnWord))\#(Sep)\#(_ssnDigits)\b"#
				account: #"(?i)(?:account|(?:\b|_)(?:acct|a/c|routing|aba))\#(Sep)\#(_accountDigits)\b"#
			}
		}
	}

	// _keyed matches a key of an object that ends in word, with digits as its value,
	// in JSON as text. In a string each quote has a backslash before it, so "key":
	// is always a key.
	_keyed: {
		word:   string
		digits: string
		out:    #""([^"\\]*(?i:(\#(word)))(?:[ _-]{0,2}(?i:number|num|no|nr))?s?)":"?(\#(digits))"?([,}])"#
	}

	// _replace is CEL that replaces in a field of the request, by the rules in their
	// order.
	_replace: {
		field: string
		rules: [...]
		out: "json(toJson(llmRequest.\(field))" + strings.Join([for R in rules {".regexReplaceAll(\(json.Marshal(R[0].out)), \(json.Marshal(R[1])))"}], "") + ")"
	}

	// The names of the kinds must differ, since the log has them alone.
	_unique: true & list.UniqueItems([for K in Kinds {K.name}])
}
