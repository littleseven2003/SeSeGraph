// 画廊接口客户端：列表筛选、详情与标签读取。
import { ApiError } from './client.ts'

export interface GalleryItem {
  id: number
  title: string
  /** 列表展示用的一段说明，最多 240 字；详情用 description 读全文。 */
  description_excerpt: string
  cover_url: string
  cover_thumb_path: string
  image_count: number
  status: string
  publish_state: string
  public: boolean
  disabled: boolean
  tags: string[]
  telegraph_urls: string[]
  /** 选填下载链接，空串表示未填写。 */
  download_url: string
  /** 选填处理方式，空串表示未填写。 */
  process_method: string
  published_at: string
  created_at: string
  updated_at: string
  /** 上次同步到的累计浏览量；views_updated_at 为空表示尚未同步。 */
  views_count: number
  views_updated_at: string | null
}

/** ViewsRefresh 是手动刷新浏览量的结果，cached 表示命中冷却、直接返回缓存。 */
export interface ViewsRefresh {
  post_id: number
  views_count: number
  views_updated_at: string | null
  cached: boolean
  /** 最近一次联网失败时为 true，界面应显示缓存而不是「刚刚已更新」。 */
  failed: boolean
}

export interface GalleryPage {
  items: GalleryItem[]
  total: number
  page: number
  page_size: number
}

export interface GalleryImage {
  sort_order: number
  item_key?: string
  short_code: string
  mime_type: string
  file_size: number
  status: string
  /** 内容版本，生成缩略图后带上它回存。 */
  media_version: string
  /** 服务端已落盘的小图地址；为空表示还没生成。 */
  thumb_url: string
}

export interface PostDetail extends GalleryItem {
  description: string
  /** 图集正在删除时停用分享，并保留删除重试入口。 */
  pending_delete: boolean
  author_name: string
  upload_mode: string
  error_message?: string
  publish_error?: string
  telegraph_paths: string[]
  images: GalleryImage[]
  public_base_url: string
  /** 当前封面来源序号，0 表示未选择封面。 */
  cover_sort_order: number
}

export interface TagCount {
  name: string
  count: number
}

export interface GalleryQuery {
  q: string
  tags: string[]
  page: number
  pageSize: number
  /** synced 只看已同步完成的图集；不传保持原有全部范围。 */
  scope?: 'synced'
}

export interface PostMetadata {
  title: string
  description: string
  author_name: string
  /** 省略保留原值，空串清空。 */
  download_url?: string
  /** 省略保留原值，空串清空。 */
  process_method?: string
  /** 省略保留原标签，空数组清空。 */
  tags?: string[]
}

async function galleryRequest(path: string, init?: RequestInit): Promise<Response> {
  const response = await fetch(path, { credentials: 'same-origin', ...init })
  if (!response.ok) {
    let message = '请求失败，请稍后重试'
    try {
      const body = (await response.json()) as { error?: unknown }
      if (typeof body.error === 'string' && body.error.trim() !== '') {
        message = body.error
      }
    } catch {
      // 响应不是 JSON 时保留统一说明
    }
    throw new ApiError(response.status, message)
  }
  return response
}

// fetchGallery 按关键词、多标签与分页读取画廊列表。
export async function fetchGallery(query: GalleryQuery): Promise<GalleryPage> {
  const params = new URLSearchParams()
  if (query.q !== '') params.set('q', query.q)
  for (const tag of query.tags) params.append('tag', tag)
  params.set('page', String(query.page))
  params.set('page_size', String(query.pageSize))
  if (query.scope === 'synced') params.set('scope', 'synced')
  return (await (await galleryRequest('/api/posts?' + params.toString())).json()) as GalleryPage
}

// fetchPostDetail 读取单帖详情与图片清单。
export async function fetchPostDetail(id: number): Promise<PostDetail> {
  return (await (await galleryRequest('/api/posts/' + String(id))).json()) as PostDetail
}

// fetchTags 读取标签及关联数量，传 synced 时与已同步画廊同一范围。
export async function fetchTags(scope?: 'synced'): Promise<TagCount[]> {
  const suffix = scope === 'synced' ? '?scope=synced' : ''
  const body = (await (await galleryRequest('/api/tags' + suffix)).json()) as { items: TagCount[] }
  return body.items
}

// refreshPostViews 手动刷新单帖浏览量；冷却期内后端直接返回缓存。
export async function refreshPostViews(id: number): Promise<ViewsRefresh> {
  const response = await galleryRequest('/api/posts/' + String(id) + '/views/refresh', { method: 'POST' })
  return (await response.json()) as ViewsRefresh
}

// updatePost 更新标题、说明与作者；已发布帖会先同步远端页面再落本地。
export async function updatePost(id: number, meta: PostMetadata): Promise<PostMetadata> {
  const response = await galleryRequest('/api/posts/' + String(id), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(meta),
  })
  return (await response.json()) as PostMetadata
}

// setPostDisabled 把单帖熔断写成目标状态：禁用后短码立即 404，恢复沿用原有公开授权。
// 发送目标值而非翻转，超时重试同一目标保持原状态。
export async function setPostDisabled(
  id: number,
  disabled: boolean,
): Promise<{ id: number; disabled: boolean; public: boolean }> {
  const response = await galleryRequest('/api/posts/' + String(id) + '/toggle', {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ disabled }),
  })
  return (await response.json()) as { id: number; disabled: boolean; public: boolean }
}

// deletePost 永久删除图集：服务端先清空远端页面，成功后才移除本地记录。
export async function deletePost(id: number): Promise<void> {
  await galleryRequest('/api/posts/' + String(id), { method: 'DELETE' })
}
