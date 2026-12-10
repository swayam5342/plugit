import { asset, SITE_URL } from '../lib';

export const dynamic = 'force-static';

export default function robots() {
  return {
    rules: { userAgent: '*', allow: '/' },
    sitemap: `${SITE_URL}${asset('/sitemap.xml')}`,
  };
}
