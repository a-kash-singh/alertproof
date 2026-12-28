package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
	"gopkg.in/yaml.v3"
)

var promql = parser.NewParser(parser.Options{EnableExperimentalFunctions: true, EnableBinopFillModifiers: true})

// change is one way to break a rule. If it is not noticed, the changes in "then" are not tried:
// they are smaller versions of it.
type change struct {
	text  string
	line  int
	field string
	value string // empty removes the field
	then  []change
}

type rule struct {
	file    string
	name    string
	alert   string
	doc     *yaml.Node
	node    *yaml.Node
	changes []change

	unseen  bool // no test depends on the rule
	noticed int
	missed  []change
}

func field(node *yaml.Node, name string) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == name {
			return node.Content[i+1]
		}
	}
	return nil
}

func readRules(file string, all bool) ([]*rule, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	// Every rule gets its own copy of the document, so that rules can be changed at the same time
	parse := func() (*yaml.Node, []*yaml.Node, error) {
		doc := &yaml.Node{}
		if err := yaml.Unmarshal(content, doc); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		var nodes []*yaml.Node
		if len(doc.Content) > 0 {
			if groups := field(doc.Content[0], "groups"); groups != nil {
				for _, group := range groups.Content {
					if rules := field(group, "rules"); rules != nil {
						nodes = append(nodes, rules.Content...)
					}
				}
			}
		}
		return doc, nodes, nil
	}
	_, nodes, err := parse()
	if err != nil {
		return nil, err
	}
	var rules []*rule
	for i := range nodes {
		doc, nodes, err := parse()
		if err != nil {
			return nil, err
		}
		r := &rule{file: file, doc: doc, node: nodes[i]}
		expr := field(r.node, "expr")
		if expr == nil {
			return nil, fmt.Errorf("%s:%d: rule without expr", file, r.node.Line)
		}
		if err := r.plan(expr, all); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, expr.Line, err)
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func (r *rule) plan(expr *yaml.Node, all bool) error {
	unseen := change{line: r.node.Line, field: "expr", value: "vector(0) == 1"}
	if name := field(r.node, "alert"); name != nil {
		r.name, r.alert = name.Value, name.Value
		if labels := field(r.node, "labels"); labels != nil {
			if severity := field(labels, "severity"); severity != nil {
				r.name += " (" + severity.Value + ")"
			}
		}
	} else if name := field(r.node, "record"); name != nil {
		r.name = name.Value
	}
	var err error
	if unseen.then, err = exprChanges(expr, all); err != nil {
		return err
	}
	for _, name := range []string{"for", "keep_firing_for"} {
		node := field(r.node, name)
		if node == nil {
			continue
		}
		duration, err := model.ParseDuration(node.Value)
		if err != nil {
			return err
		}
		if duration == 0 {
			continue
		}
		unseen.then = append(unseen.then, change{
			text: fmt.Sprintf("without \"%s: %s\"", name, node.Value), line: node.Line, field: name,
			then: []change{{
				text: fmt.Sprintf("with \"%s: %s\" instead of %s", name, 2*duration, node.Value),
				line: node.Line, field: name, value: (2 * duration).String(),
			}},
		})
	}
	r.changes = []change{unseen}
	return nil
}

// test tries the changes, with a function that tells if the tests notice the new content of the file.
func (r *rule) test(noticed func([]byte) (bool, error)) error {
	var walk func([]change) error
	walk = func(changes []change) error {
		for _, c := range changes {
			content, err := r.with(c)
			if err != nil {
				return err
			}
			seen, err := noticed(content)
			if err != nil {
				return err
			}
			if !seen {
				r.missed = append(r.missed, c)
				continue
			}
			r.noticed++
			if err := walk(c.then); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(r.changes)
	r.unseen = r.noticed == 0
	if !r.unseen {
		r.noticed-- // that the rule is tested at all is counted on its own
	}
	return err
}

func (r *rule) with(c change) ([]byte, error) {
	old := r.node.Content
	defer func() { r.node.Content = old }()
	r.node.Content = nil
	for i := 0; i+1 < len(old); i += 2 {
		if old[i].Value != c.field {
			r.node.Content = append(r.node.Content, old[i], old[i+1])
		} else if c.value != "" {
			r.node.Content = append(r.node.Content, old[i], &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: c.value})
		}
	}
	return yaml.Marshal(r.doc)
}

func exprChanges(node *yaml.Node, all bool) ([]change, error) {
	text := node.Value
	root, err := promql.ParseExpr(text)
	if err != nil {
		return nil, err
	}
	original := root.String()
	line := func(offset int) int {
		if node.Style&yaml.LiteralStyle == 0 {
			return node.Line
		}
		return node.Line + 1 + strings.Count(text[:offset], "\n")
	}
	// add makes a change from the new text of the expression, or nil if that means the same
	add := func(at parser.Node, description, value string) []change {
		parsed, err := promql.ParseExpr(value)
		if err != nil || parsed.String() == original {
			return nil
		}
		return []change{{text: description, line: line(int(at.PositionRange().Start)), field: "expr", value: value}}
	}
	source := func(n parser.Node) string {
		p := n.PositionRange()
		return text[p.Start:p.End]
	}
	replace := func(n parser.Node, by string) string {
		p := n.PositionRange()
		return text[:p.Start] + by + text[p.End:]
	}

	var changes []change
	parser.Inspect(root, func(n parser.Node, _ []parser.Node) error {
		switch n := n.(type) {
		case *parser.BinaryExpr:
			left, right := source(n.LHS), source(n.RHS)
			between := text[n.LHS.PositionRange().End:n.RHS.PositionRange().Start]
			// swap replaces the operator and leaves the rest, such as "on (instance)"
			swap := func(by string) string {
				return replace(n, left+strings.Replace(between, n.Op.String(), by, 1)+right)
			}
			drop := func(operand parser.Expr, keep string) []change {
				return add(operand, fmt.Sprintf("without \"%s %s\"", n.Op, short(operand)), replace(n, keep))
			}
			switch {
			case n.Op.IsComparisonOperator():
				var smaller []change
				if by, ok := map[string]string{">": ">=", ">=": ">", "<": "<=", "<=": "<"}[n.Op.String()]; ok {
					smaller = add(n.RHS, fmt.Sprintf("\"%s %s\" instead of \"%s %s\"", by, short(n.RHS), n.Op, short(n.RHS)), swap(by))
					if number, ok := n.RHS.(*parser.NumberLiteral); ok {
						for _, factor := range []float64{2, 0.5} {
							by := (&parser.NumberLiteral{Val: number.Val * factor}).String()
							smaller = append(smaller, add(n.RHS, fmt.Sprintf("\"%s %s\" instead of \"%s %s\"", n.Op, by, n.Op, right),
								replace(n.RHS, by))...)
						}
					}
				}
				if n.ReturnBool {
					changes = append(changes, smaller...)
					break
				}
				for _, c := range drop(n.RHS, left) {
					c.then = smaller
					changes = append(changes, c)
				}
			case n.Op == parser.LAND || n.Op == parser.LUNLESS:
				changes = append(changes, drop(n.RHS, left)...)
			case n.Op == parser.LOR:
				changes = append(changes, add(n.LHS, fmt.Sprintf("without \"%s or\"", short(n.LHS)), replace(n, right))...)
				changes = append(changes, drop(n.RHS, left)...)
			default:
				if by, ok := map[string]string{"+": "-", "-": "+", "*": "/", "/": "*"}[n.Op.String()]; ok {
					changes = append(changes, add(n.RHS, fmt.Sprintf("\"%s %s\" instead of \"%s %s\"", by, short(n.RHS), n.Op, short(n.RHS)), swap(by))...)
				}
			}
		case *parser.AggregateExpr:
			if n.Without {
				break
			}
			grouping := n.Grouping
			for i, name := range grouping {
				n.Grouping = append(append([]string(nil), grouping[:i]...), grouping[i+1:]...)
				value := root.String()
				n.Grouping = grouping
				changes = append(changes, add(n, fmt.Sprintf("without \"%s\" in \"%s by (%s)\"", name, n.Op, strings.Join(grouping, ", ")), value)...)
			}
		case *parser.MatrixSelector:
			if !all || n.Range == 0 {
				break
			}
			old := n.Range
			n.Range *= 2
			value := root.String()
			n.Range = old
			changes = append(changes, add(n, fmt.Sprintf("[%s] instead of [%s]", model.Duration(2*old), model.Duration(old)), value)...)
		case *parser.VectorSelector:
			if !all {
				break
			}
			matchers := n.LabelMatchers
			for i, m := range matchers {
				if m.Name == labels.MetricName {
					continue
				}
				n.LabelMatchers = append(append([]*labels.Matcher(nil), matchers[:i]...), matchers[i+1:]...)
				value := root.String()
				n.LabelMatchers = matchers
				changes = append(changes, add(n, fmt.Sprintf("without {%s} on %s", m, n.Name), value)...)
			}
		}
		return nil
	})
	return changes, nil
}

func short(n parser.Node) string {
	text := strings.Join(strings.Fields(n.String()), " ")
	if len(text) > 60 {
		text = text[:57] + "..."
	}
	return text
}
