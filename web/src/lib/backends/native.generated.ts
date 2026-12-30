// Generated from Gleanleaf OpenAPI by types.mjs.
export interface Feed {
  "error": string
  "folder": string
  "id": number
  "interval": number
  "kind": "rss" | "web" | "newsletter"
  "last_checked": string
  "last_success": string
  "selector": string
  "title": string
  "unread": number
  "url": string
}

export interface Article {
  "content": string
  "feed_id": number
  "id": number
  "published": string
  "read": boolean
  "starred": boolean
  "title": string
  "url": string
}
