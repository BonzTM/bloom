package definition

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
)

// Read checks a definition and returns it. The error is an *Error. Nothing of a
// refused definition is returned, because half of one could do the wrong thing.
func Read(data []byte) (definition *Definition, err error) {
	// The parsers for YAML, CSS, and expressions are from outside, and the input is
	// hostile. A panic in one of them must refuse this file and not stop Bloom.
	defer func() {
		if recover() != nil {
			definition, err = nil, &Error{Text: "the file cannot be read"}
		}
	}()
	root, problem := readTree(data)
	if problem != nil {
		return nil, problem
	}
	r := &reader{answer: AnswerHTML}
	definition = &Definition{}
	r.findAnswer(root)
	r.object(root, r.definition(definition))
	r.checkWhole(root, definition)
	r.checkUsed(definition)
	r.checkFields(root, definition)
	if r.problem != nil {
		return nil, r.problem
	}
	return definition, nil
}

func (r *reader) definition(d *Definition) map[string]read {
	return map[string]read{
		"id": r.matching(&d.ID, siteID), "name": r.text(&d.Name), "description": r.text(&d.Description), "language": r.matching(&d.Language, languageCode),
		"type": r.oneOf(&d.Type, siteTypes...), "encoding": r.encoding(d), "replaces": r.matchingTexts(&d.Replaces, siteID),
		"links": r.links(&d.Links), "legacylinks": r.links(&d.LegacyLinks), "certificates": r.matchingTexts(&d.Certificates, fingerprint),
		"requestDelay": r.seconds(&d.RequestDelay), "followredirect": r.flag(&d.FollowRedirect),
		"testlinktorrent": r.flag(&d.TestLinkTorrent),
		"settings":        func(node *yaml.Node) { r.list(node, func(entry *yaml.Node) { r.setting(entry, d) }) },
		"caps":            func(node *yaml.Node) { r.capabilities(node, &d.Capabilities) },
		"login": func(node *yaml.Node) {
			d.Login = &Login{}
			r.login(node, d.Login)
		},
		"search": func(node *yaml.Node) { r.search(node, &d.Search) },
		"download": func(node *yaml.Node) {
			d.Download = &Download{}
			r.download(node, d.Download)
		},
	}
}

// checkWhole finds what is missing.
func (r *reader) checkWhole(root *yaml.Node, d *Definition) {
	for _, part := range []struct {
		name    string
		missing bool
	}{
		{"id", d.ID == ""},
		{"name", d.Name == ""},
		{"links", len(d.Links) == 0},
		{"caps.modes", len(d.Capabilities.Modes) == 0},
		{"search.paths", len(d.Search.Paths) == 0},
		{"search.rows.selector", d.Search.Rows.Selector.Source.Source == ""},
		{"search.fields.title", !d.hasField("title")},
		{"search.fields.download, magnet, or infohash", !d.hasField("download", "magnet", "infohash")},
	} {
		if part.missing {
			r.fail(root, "%s is missing", part.name)
		}
	}
}

// checkUsed finds a setting or a field that a template names and the file does not
// have. It would be an error or empty in each search.
func (r *reader) checkUsed(d *Definition) {
	for _, value := range r.used {
		group, name, _ := strings.Cut(value.name, ".")
		known, kind := true, ""
		switch group {
		case "Config":
			kind = "setting"
			known = name == "sitelink" || slices.ContainsFunc(d.Settings, func(setting Setting) bool { return setting.Name == name })
		case "Result":
			kind = "field"
			known = d.hasField(name)
		}
		if !known {
			r.place = value.place
			r.fail(value.node, "the file uses the %s%s, which it does not have", kind, named(name))
		}
	}
}

// checkFields finds a field that is no value of a result and that no template uses, such
// as a misspelled one. Its value would be lost.
func (r *reader) checkFields(root *yaml.Node, d *Definition) {
	for _, field := range d.Search.Fields {
		isUsed := func(value usedValue) bool { return value.name == "Result."+field.Name }
		if !slices.Contains(resultFields, field.Name) && !strings.HasPrefix(field.Name, "_") && !slices.ContainsFunc(r.used, isUsed) {
			r.place = []string{"search", "fields"}
			r.fail(child(root, "search"), "the field%s is no value of a result, and no template uses it", named(field.Name))
		}
	}
}

// findAnswer looks ahead, because the format of the answer decides how to read the
// selectors, and it can stand behind them in the file.
func (r *reader) findAnswer(root *yaml.Node) {
	formats := map[string]bool{}
	for _, path := range children(child(root, "search"), "paths") {
		format := "html"
		if node := child(child(path, "response"), "type"); node != nil {
			format = node.Value
		}
		formats[format] = true
	}
	switch {
	case len(formats) > 1:
		r.fail(root, "the paths of the search have different types of answers")
	case formats["json"]:
		r.answer = AnswerJSON
	case formats["xml"]:
		r.answer = AnswerXML
	}
}

func child(node *yaml.Node, name string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == name {
			return node.Content[index+1]
		}
	}
	return nil
}

// children returns the entries of a list. A single value counts as a list of one, as
// for reader.list.
func children(node *yaml.Node, name string) []*yaml.Node {
	switch list := child(node, name); {
	case list == nil:
		return nil
	case list.Kind == yaml.SequenceNode:
		return list.Content
	default:
		return []*yaml.Node{list}
	}
}

func (r *reader) encoding(d *Definition) read {
	return func(node *yaml.Node) {
		d.Encoding = r.scalar(node)
		charset, err := htmlindex.Get(d.Encoding)
		if err != nil {
			r.fail(node, "unknown encoding")
			return
		}
		if charset != unicode.UTF8 {
			d.Charset = charset
		}
	}
}

func (d *Definition) hasField(names ...string) bool {
	return slices.ContainsFunc(d.Search.Fields, func(field Field) bool { return slices.Contains(names, field.Name) })
}

func (r *reader) matchingTexts(target *[]string, form *regexp.Regexp) read {
	return func(node *yaml.Node) {
		r.list(node, func(entry *yaml.Node) {
			var text string
			r.matching(&text, form)(entry)
			*target = append(*target, text)
		})
	}
}

func (r *reader) links(target *[]string) read {
	return func(node *yaml.Node) {
		r.list(node, func(entry *yaml.Node) {
			link := r.scalar(entry)
			address, err := url.Parse(link)
			if err != nil || address.Host == "" || address.User != nil || address.Scheme != "http" && address.Scheme != "https" {
				r.fail(entry, "this is not the address of a site")
			}
			*target = append(*target, link)
		})
	}
}

func (r *reader) seconds(target *time.Duration) read {
	return func(node *yaml.Node) {
		seconds, err := strconv.ParseFloat(r.scalar(node), 64)
		if err != nil || !(seconds >= 0 && seconds <= 3600) {
			r.fail(node, "a number of seconds from 0 to 3600 is expected here")
			return
		}
		*target = time.Duration(seconds * float64(time.Second))
	}
}

func (r *reader) setting(node *yaml.Node, d *Definition) {
	var setting Setting
	r.object(node, map[string]read{
		"name": r.matching(&setting.Name, settingName), "type": r.oneOf(&setting.Type, settingTypes...), "label": r.text(&setting.Label),
		"default": r.text(&setting.Default), "options": func(node *yaml.Node) {
			r.choices(node, func(value string, _, label *yaml.Node) {
				setting.Options = append(setting.Options, Option{Value: value, Label: r.scalar(label)})
			})
		},
	})
	if (setting.Type == "select") != (len(setting.Options) > 0) {
		r.fail(node, "a setting has options when its type is select, and only then")
	}
	isChoice := func(option Option) bool { return option.Value == setting.Default }
	if len(setting.Options) > 0 && !slices.ContainsFunc(setting.Options, isChoice) {
		setting.Default = setting.Options[0].Value
	}
	if setting.Secret() {
		setting.Default = ""
	}
	d.Settings = append(d.Settings, setting)
}

func (r *reader) capabilities(node *yaml.Node, c *Capabilities) {
	r.object(node, map[string]read{
		"allowrawsearch": r.flag(&c.AllowRawSearch), "allowtvsearchimdb": r.flag(&c.AllowTVSearchIMDb),
		"categories": func(node *yaml.Node) {
			r.choices(node, func(id string, _, common *yaml.Node) {
				category := Category{ID: id}
				r.oneOf(&category.Common, commonCategories...)(common)
				c.Categories = append(c.Categories, category)
			})
		},
		"categorymappings": func(node *yaml.Node) {
			r.list(node, func(entry *yaml.Node) {
				var category Category
				r.object(entry, map[string]read{
					"id": r.text(&category.ID), "cat": r.oneOf(&category.Common, commonCategories...), "desc": r.text(&category.Description),
					"default": r.flag(&category.Default),
				})
				c.Categories = append(c.Categories, category)
			})
		},
		"modes": func(node *yaml.Node) {
			c.Modes = map[string][]string{}
			r.pairs(node, func(mode string, key, value *yaml.Node) {
				known, ok := searchModes[mode]
				if !ok {
					r.fail(key, "unknown kind of search%s", named(mode))
				}
				var parameters []string
				r.list(value, func(entry *yaml.Node) {
					parameter := r.scalar(entry)
					if !slices.Contains(known, parameter) {
						r.fail(entry, "unknown parameter of a search")
					}
					parameters = append(parameters, parameter)
				})
				c.Modes[mode] = parameters
			})
		},
	})
}

func (r *reader) login(node *yaml.Node, l *Login) {
	r.object(node, map[string]read{
		"method": r.oneOf(&l.Method, loginMethods...), "path": r.template(&l.Path), "submitpath": r.template(&l.SubmitPath),
		"form": r.optionalSelector(&l.Form, AnswerHTML), "inputs": r.inputs(&l.Inputs), "headers": r.headers(&l.Headers),
		"cookies": r.texts(&l.Cookies), "selectors": r.flag(&l.InputsAreSelectors), "error": r.errorRules(&l.Errors),
		"selectorinputs": r.fields(&l.SelectorInputs, AnswerHTML),
		"captcha": func(node *yaml.Node) {
			l.Captcha = &Captcha{}
			var kind string
			r.object(node, map[string]read{
				"type": r.oneOf(&kind, "image"), "selector": r.selector(&l.Captcha.Selector, AnswerHTML), "input": r.text(&l.Captcha.Input),
			})
		},
		"test": func(node *yaml.Node) {
			l.Test = &LoginTest{}
			r.object(node, map[string]read{
				"path": r.template(&l.Test.Path), "selector": r.optionalSelector(&l.Test.Selector, AnswerHTML),
			})
		},
	})
	if !l.InputsAreSelectors {
		return
	}
	if l.Method != "" && l.Method != "form" {
		r.fail(node, "only a login with a form can find its fields with selectors")
	}
	find := func(field string) *Selector {
		selector, err := newSelector(Template{Source: field}, AnswerHTML)
		r.check(node, err)
		return &selector
	}
	for index := range l.Inputs {
		l.Inputs[index].Field = find(l.Inputs[index].Name)
	}
	if l.Captcha != nil {
		l.Captcha.Field = find(l.Captcha.Input)
	}
}

func (r *reader) errorRules(target *[]ErrorRule) read {
	return func(node *yaml.Node) {
		r.list(node, func(entry *yaml.Node) {
			var rule ErrorRule
			r.object(entry, map[string]read{
				"selector": r.selector(&rule.Selector, AnswerHTML),
				"message": func(node *yaml.Node) {
					rule.Message = &Block{}
					r.object(node, r.block(rule.Message, AnswerHTML))
				},
			})
			*target = append(*target, rule)
		})
	}
}

func (r *reader) search(node *yaml.Node, s *Search) {
	s.Answer = r.answer
	r.object(node, map[string]read{
		"path": func(node *yaml.Node) {
			var path Path
			r.template(&path.Path)(node)
			s.Paths = append(s.Paths, path)
		},
		"paths":  func(node *yaml.Node) { r.list(node, func(entry *yaml.Node) { r.path(entry, s) }) },
		"inputs": r.inputs(&s.Inputs), "headers": r.headers(&s.Headers), "error": r.errorRules(&s.Errors),
		"keywordsfilters": r.filters(&s.KeywordsFilters, valueFilters), "allowEmptyInputs": r.flag(&s.AllowEmptyInputs),
		"rows": func(node *yaml.Node) { r.rows(node, &s.Rows) }, "fields": r.fields(&s.Fields, r.answer),
	})
}

func (r *reader) path(node *yaml.Node, s *Search) {
	var path Path
	inherit := true
	r.object(node, map[string]read{
		"path": r.template(&path.Path), "method": r.method(&path.Method), "inputs": r.inputs(&path.Inputs),
		"inheritinputs": r.flag(&inherit), "followredirect": r.flag(&path.FollowRedirect), "categories": r.texts(&path.Categories),
		"response": func(node *yaml.Node) {
			var format string
			r.object(node, map[string]read{
				"type": r.oneOf(&format, "html", "json", "xml"),
				"noResultsMessage": func(node *yaml.Node) {
					path.NoResults = new(string)
					r.text(path.NoResults)(node)
				},
			})
		},
	})
	path.OwnInputsOnly = !inherit
	s.Paths = append(s.Paths, path)
}

// method reads get or post, which a condition can choose. It is checked in each branch.
func (r *reader) method(target *Template) read {
	return func(node *yaml.Node) {
		r.template(target)(node)
		if r.problem != nil {
			return
		}
		methods, err := target.samples()
		r.check(node, err)
		for _, method := range methods {
			if !slices.Contains(requestMethods, strings.ToLower(method)) {
				r.fail(node, "the format does not know this word")
			}
		}
	}
}

func (r *reader) rows(node *yaml.Node, rows *Rows) {
	r.object(node, map[string]read{
		"selector": r.selector(&rows.Selector, r.answer), "after": r.number(&rows.After), "attribute": r.text(&rows.Attribute),
		"multiple": r.flag(&rows.Multiple), "missingAttributeEqualsNoResults": r.flag(&rows.MissingAttributeIsNoRows),
		"filters": r.filters(&rows.Filters, rowFilters),
		"count": func(node *yaml.Node) {
			rows.Count = &Selector{}
			r.object(node, map[string]read{"selector": r.selector(rows.Count, r.answer)})
		},
		"dateheaders": func(node *yaml.Node) {
			rows.DateHeaders = &Block{}
			r.object(node, r.block(rows.DateHeaders, r.answer))
		},
	})
}

func (r *reader) fields(target *[]Field, answer AnswerType) read {
	return func(node *yaml.Node) {
		r.pairs(node, func(name string, key, value *yaml.Node) {
			field := Field{}
			var modifier string
			field.Name, modifier, _ = strings.Cut(name, "|")
			field.Append = modifier == "append"
			if field.Name == "" || modifier != "" && !field.Append {
				r.fail(key, "unknown instruction%s", named(name))
			}
			r.object(value, r.block(&field.Block, answer))
			*target = append(*target, field)
		})
	}
}

// attribute reads the name of an attribute. The trees of pages and XML answers have them
// in small letters. A value of a JSON answer has none: its selector names it, as in
// meta.name.
func (r *reader) attribute(target *string, answer AnswerType) read {
	return func(node *yaml.Node) {
		if answer == AnswerJSON {
			r.fail(node, "attribute is only for pages and XML answers")
			return
		}
		*target = strings.ToLower(r.scalar(node))
	}
}

func (r *reader) remove(target **Selector, answer AnswerType) read {
	return func(node *yaml.Node) {
		if answer == AnswerJSON {
			r.fail(node, "remove is only for pages")
			return
		}
		r.optionalSelector(target, answer)(node)
	}
}

func (r *reader) block(b *Block, answer AnswerType) map[string]read {
	return map[string]read{
		"text": r.optionalTemplate(&b.Text), "selector": r.optionalSelector(&b.Selector, answer), "attribute": r.attribute(&b.Attribute, answer),
		"remove": r.remove(&b.Remove, answer), "filters": r.filters(&b.Filters, valueFilters),
		"optional": r.flag(&b.Optional), "default": r.optionalTemplate(&b.Default),
		"case": func(node *yaml.Node) {
			r.choices(node, func(match string, key, value *yaml.Node) {
				entry := Case{Match: match}
				r.template(&entry.Value)(value)
				if match != "*" && answer != AnswerJSON {
					r.optionalSelector(&entry.Selector, answer)(key)
				}
				b.Case = append(b.Case, entry)
			})
		},
	}
}

func (r *reader) download(node *yaml.Node, d *Download) {
	r.object(node, map[string]read{
		"method": r.oneOf(&d.Method, requestMethods...), "headers": r.headers(&d.Headers),
		"before": func(node *yaml.Node) {
			d.Before = &Before{}
			r.object(node, map[string]read{
				"path": r.template(&d.Before.Path), "method": r.oneOf(&d.Before.Method, requestMethods...), "inputs": r.inputs(&d.Before.Inputs),
			})
		},
		"selectors": func(node *yaml.Node) {
			r.list(node, func(entry *yaml.Node) {
				var block Block
				r.object(entry, r.block(&block, AnswerHTML))
				d.Selectors = append(d.Selectors, block)
			})
		},
		"infohash": func(node *yaml.Node) {
			d.InfoHash = &InfoHash{}
			part := func(block *Block) read { return func(node *yaml.Node) { r.object(node, r.block(block, AnswerHTML)) } }
			r.object(node, map[string]read{
				"hash": part(&d.InfoHash.Hash), "title": part(&d.InfoHash.Title), "usebeforeresponse": r.flag(&d.InfoHash.FromBefore),
			})
		},
	})
}
