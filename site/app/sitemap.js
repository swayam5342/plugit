import { asset, SITE_URL } from '../lib';

export const dynamic = 'force-static';

// robots.txt stays out: crawlers fetch it by its fixed path, and a sitemap lists only pages and documents.
export default function sitemap() {
  return [
    { url: `${SITE_URL}${asset('/')}`, changeFrequency: 'monthly', priority: 1 },
    { url: `${SITE_URL}${asset('/llms.txt')}`, changeFrequency: 'monthly', priority: 0.3 },
  ];
}
