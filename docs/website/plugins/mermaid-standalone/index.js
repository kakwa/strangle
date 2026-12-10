// Local plugin that registers the client module enhancing rendered Mermaid
// diagrams with a button opening the SVG in a new tab at its natural size.
module.exports = function mermaidStandalonePlugin(context, options) {
  return {
    name: 'mermaid-standalone',
    getClientModules() {
      return [require.resolve('./client')];
    },
  };
};