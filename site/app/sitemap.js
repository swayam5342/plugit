import { asset, SITE_URL } from '../lib';

export const dynamic = 'force-static';

export default function sitemap() {
  return [{ url: `${SITE_URL}${asset('/')}`, changeFrequency: 'monthly', priority: 1 }];
}
