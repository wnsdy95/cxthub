import { answer } from './answer.mjs';
// Written by scripts/build-cloudflare.mjs. Without it there is nothing to deploy.
import site from './site.json';

export default {
  fetch: (request, env) => answer(request, env, site),
};
