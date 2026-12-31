// ESLint rule: text a person reads comes from messages/<locale>.json, not from
// the markup of a component. It looks at the text between tags and at the
// attributes that are read out or shown. A string inside {…} or in the script
// is not seen; that is for the review.
const SPOKEN = new Set(['alt', 'title', 'placeholder', 'aria-label', 'aria-description']);
const NOT_TEXT = new Set(['SvelteStyleElement', 'SvelteScriptElement']);
// Names that are the same in every language.
const NAMES = /\b(Archivist|ZIP|JSON|NDJSON|GitHub)\b/g;

const isText = (s) => /\p{L}{2,}/u.test(s.replace(/&\w+;/g, '').replace(NAMES, ''));

export default {
  meta: {
    type: 'problem',
    schema: [],
    messages: { text: 'Hard-coded text "{{text}}": put it into messages/en.json (docs/i18n.md).' }
  },
  create(context) {
    const report = (node, text) =>
      context.report({ node, messageId: 'text', data: { text: text.trim().slice(0, 40) } });
    return {
      SvelteText(node) {
        if (!NOT_TEXT.has(node.parent.type) && isText(node.value)) report(node, node.value);
      },
      'SvelteAttribute > SvelteLiteral'(node) {
        if (SPOKEN.has(node.parent.key.name) && isText(node.value)) report(node, node.value);
      }
    };
  }
};
