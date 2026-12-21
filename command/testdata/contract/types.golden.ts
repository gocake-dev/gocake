export interface AdminItemCreate {
  name?: string;
}

export interface AdminItemUpdate {
  done?: boolean;
}

export interface AdminItemResponse {
  item: Item;
}

export interface AdminItemListResponse {
  items: Item[];
  paging: Paging;
}

export interface Category {
  id: number;
  parent_id: number | null;
  name: string;
  "url-slug": string;
  parent?: Category;
  children?: Category[];
}

export interface CategoryResponse {
  category: Category;
}

export interface CategoryListResponse {
  categories: Category[];
  paging: Paging;
}

export interface Item {
  id: number;
  name: string;
  done: boolean;
  created: string;
  modified: string;
}

export interface ItemCreate {
  name?: string;
  done?: boolean;
}

export interface ItemUpdate {
  name?: string;
  done?: boolean;
}

export interface ItemResponse {
  item: Item;
}

export interface ItemListResponse {
  items: Item[];
  paging: Paging;
}

export interface Note {
  id: number;
  item_id: number;
  body: string;
  pinned: boolean | null;
  rating?: number;
  item?: Item;
  tags: ContractTag[] | null;
}

export interface NoteCreate {
  body?: string;
  pinned?: boolean | null;
  rating?: number | null;
  item_id?: number;
  tags?: { _ids: (number | string)[] | null };
  tag_ids?: (number | string)[] | null;
}

export interface NoteUpdate {
  body?: string;
  pinned?: boolean | null;
  rating?: number | null;
  item_id?: number;
  tags?: { _ids: (number | string)[] | null };
  tag_ids?: (number | string)[] | null;
}

export interface NoteResponse {
  note: Note;
}

export interface NoteListResponse {
  notes: Note[];
  paging: Paging;
}

export interface ContractTag {
  id: number;
  label: string;
}

export interface Paging {
  page: number;
  per_page: number;
  count: number;
  total_count: number;
  page_count: number;
  has_prev: boolean;
  has_next: boolean;
}

export type ValidationNode =
  | string
  | ValidationNode[]
  | { [key: string]: ValidationNode };

export interface ValidationErrors {
  errors: { [key: string]: ValidationNode };
}
