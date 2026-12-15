package pelican

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const drawing = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 500">
<title>Pelican &amp; bike</title>
<g id="rear-wheel" stroke="black" fill="none">
  <circle cx="200" cy="350" r="100"/><line x1="100" y1="350" x2="300" y2="350"/>
  <animateTransform attributeName="transform" type="rotate" from="0 200 350" to="360 200 350" dur="1s" repeatCount="indefinite"/>
</g>
<g id="front-wheel" stroke="black" fill="none">
  <circle cx="600" cy="350" r="100"/><line x1="500" y1="350" x2="700" y2="350"/>
  <animateTransform attributeName="transform" type="rotate" values="0 600 350;360 600 350" dur="1000ms" repeatCount="indefinite"/>
</g>
<g id="crank">
  <line x1="360" y1="350" x2="440" y2="350" stroke="#444"/>
  <rect id="left-pedal" x="350" y="345" width="20" height="10"/>
  <rect id="right-pedal" x="430" y="345" width="20" height="10"/>
  <animateTransform attributeName="transform" type="rotate" from="0 400 350" to="360 400 350" dur="2s" repeatCount="indefinite"/>
</g>
<g id="pelican">
  <ellipse id="body" cx="340" cy="180" rx="100" ry="60" fill="white"/>
  <circle id="head" cx="410" cy="95" r="38"/>
  <polygon id="beak" points="430,85 560,100 430,105" fill="orange"/>
  <path id="pouch" d="M430 105 Q470 180 560 100 Z" fill="#fa0"/>
</g>
</svg>`

func TestAnalyzeStandaloneImage(t *testing.T) {
	text := "Here is the result\n```html\n<html><body>" + drawing + "<script>ignored()</script></body></html>\n```"
	svg, passed, err := Analyze(text)
	require.NoError(t, err)
	assert.Equal(t, []string{"canvas", "wheels", "rotation", "pedals", "pelican", "loop"}, passed)
	assert.True(t, strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg"`))
	assert.True(t, strings.HasSuffix(svg, `</svg>`))
	assert.NotContains(t, svg, "script")
	assert.Contains(t, svg, "Pelican &amp; bike")
	assert.Contains(t, svg, `<animateTransform`)
	again, passAgain, err := Analyze(svg)
	require.NoError(t, err)
	assert.Equal(t, svg, again)
	assert.Equal(t, passed, passAgain)
}

func TestAnalyzeCountsOnlyTheSVGInsideWrappingText(t *testing.T) {
	svg, passed, err := Analyze(strings.Repeat(" ", MaxSVGBytes) + drawing)
	require.NoError(t, err)
	assert.Len(t, passed, 6)
	assert.True(t, strings.HasPrefix(svg, "<svg "))
}

func TestAnalyzePartialScores(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"no rubric matches", `<svg><path d="M0 0L1 1"/></svg>`, []string{}},
		{"invalid canvas", `<svg viewBox="0 0 NaN 200"/>`, []string{}},
		{"names alone", `<svg viewBox="0,0,400,300"><g id="rear-wheel"/><g id="front-wheel"/><g id="pelican"><g id="beak"/></g></svg>`, []string{"canvas"}},
		{"same wheel twice", strings.Replace(drawing, `cx="600"`, `cx="200"`, 1), []string{"canvas", "pedals", "pelican", "loop"}},
		{"wrong axle", strings.Replace(drawing, `0 600 350;360 600 350`, `0 0 0;360 0 0`, 1), []string{"canvas", "wheels", "pedals", "pelican", "loop"}},
		{"stationary crank", strings.Replace(drawing, `360 400 350`, `0 400 350`, 1), []string{"canvas", "wheels", "rotation", "pelican", "loop"}},
		{"both pedals on one side", strings.Replace(drawing, `x="430"`, `x="370"`, 1), []string{"canvas", "wheels", "rotation", "pelican", "loop"}},
		{"missing pedal", strings.Replace(drawing, `id="left-pedal"`, ``, 1), []string{"canvas", "wheels", "rotation", "pelican", "loop"}},
		{"empty pouch", strings.Replace(drawing, `M430 105 Q470 180 560 100 Z`, ``, 1), []string{"canvas", "wheels", "rotation", "pedals", "loop"}},
		{"one cycle", strings.ReplaceAll(drawing, `indefinite`, `1`), []string{"canvas", "wheels", "rotation", "pedals", "pelican"}},
		{"zero duration", strings.Replace(drawing, `dur="1s"`, `dur="0s"`, 1), []string{"canvas", "wheels", "pedals", "pelican", "loop"}},
		{"no motion", strings.ReplaceAll(drawing, `360 `, `0 `), []string{"canvas", "wheels", "pelican"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svg, passed, err := Analyze(tc.input)
			require.NoError(t, err)
			assert.NotEmpty(t, svg)
			assert.Equal(t, tc.want, passed)
		})
	}
}

func TestAnalyzeRejectsUnscorableOutput(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  error
	}{
		{"no drawing", ErrIncomplete},
		{`<svg viewBox="0 0 800 500"><g>`, ErrIncomplete},
		{`<svg><g></svg>`, ErrIncomplete},
		{`<svg>` + strings.Repeat("x", MaxSVGBytes) + `</svg>`, ErrTooLarge},
		{`<svg>` + strings.Repeat(`<g>`, 40) + strings.Repeat(`</g>`, 40) + `</svg>`, ErrTooLarge},
		{`<!DOCTYPE svg [<!ENTITY payload "text">]><svg/>`, ErrUnsafe},
		{`<svg><?xml-stylesheet href="https://example.org"?></svg>`, ErrUnsafe},
		{`<svg xmlns="urn:foreign"/>`, ErrUnsafe},
		{`<svg><g xmlns="http://www.w3.org/1999/xhtml"/></svg>`, ErrUnsafe},
		{`<svg><foreignObject/></svg>`, ErrUnsafe},
		{`<svg><script/></svg>`, ErrUnsafe},
		{`<svg><g onload="alert(1)"/></svg>`, ErrUnsafe},
		{`<svg><rect href="#other"/></svg>`, ErrUnsafe},
		{`<svg xmlns:xlink="http://www.w3.org/1999/xlink"><g xlink:href="https://example.org"/></svg>`, ErrUnsafe},
		{`<svg><circle fill="u&#114;l(https://example.org)"/></svg>`, ErrUnsafe},
		{`<svg><path style="fill:red"/></svg>`, ErrUnsafe},
		{`<svg><animate attributeName="href" to="https://example.org"/></svg>`, ErrUnsafe},
		{`<svg><animate attributeName="opacity" values="0;url(https://example.org)"/></svg>`, ErrUnsafe},
		{`<svg><animateTransform attributeName="onload" type="rotate"/></svg>`, ErrUnsafe},
		{`<svg><g id="a" id="b"/></svg>`, ErrUnsafe},
	} {
		svg, passed, err := Analyze(tc.input)
		require.ErrorIs(t, err, tc.want, tc.input[:min(64, len(tc.input))])
		assert.Empty(t, svg)
		assert.Nil(t, passed)
	}
}
