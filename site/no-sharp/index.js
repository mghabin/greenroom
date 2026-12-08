// See package.json. Reaching this means something asked Astro to process an
// image: remove the sharp override from site/package.json, add sharp, and
// review its licences (DESIGN §15).
throw new Error('The docs site has no image library: see site/no-sharp/package.json.');
