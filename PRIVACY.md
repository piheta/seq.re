# Privacy Policy

**Last Updated:** December 4, 2025
**Contact:** m@picheta.dev

## What We Collect

### Stored Data
- **Content**: URLs, images, code, and secrets you submit (encrypted depending on your choice)
- **Metadata**: Short codes, timestamps, expiration times, content type
- **Request Logs**: IP address, HTTP method, path, status, user-agent

### Temporary Data
- **IP Addresses**: Cached in memory (~10 minutes) for rate limiting

### What We Don't Collect
- No cookies
- No analytics or tracking
- No user accounts
- No browser fingerprints

## How We Use It

- **Service operation**: Store and serve your content
- **Rate limiting**: Prevent abuse
- **Debugging**: Troubleshoot errors using logs

## End-to-End Encryption

When you use "Encrypted" mode:
- Content is encrypted **in your browser** before upload
- We store encrypted data and **cannot decrypt it**
- Encryption keys are in URL hash fragments (never sent to server)
- We see: file size, timestamps, IP addresses, metadata
- We **don't** see: your actual content or keys

## Data Retention

| Data | Retention |
|------|-----------|
| Content | 7 days (or until viewed if one-time) |
| Rate limit IPs | ~10 minutes (memory only) |
| Request logs | Until server restart |

All content automatically expires after 7 days. One-time content is deleted immediately after viewing.

## Your Rights (GDPR)

You can request:
- **Deletion**: Remove your content before expiration
- **Access**: Get a copy of your data (limited - no user accounts)

Contact m@picheta.dev to exercise these rights.

## Third Parties

### CDN Libraries
We load libraries from:
- cdn.tailwindcss.com
- unpkg.com
- cdnjs.cloudflare.com

These CDNs may log your IP address. We have no control over their data collection.

## Contact & Rights

For privacy requests or questions: m@picheta.dev

## Security

- HTTPS encryption
- Encrypted database storage
- Rate limiting
- Input validation
- Content Security Policy

**No internet service is 100% secure.** Use encryption for sensitive data.

## Open Source

seq.re is open source: https://github.com/piheta/seq.re

You can review the code or host your own instance.

---

**Questions?** m@picheta.dev
