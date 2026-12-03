'use client';

import { Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { useRouter, useSearchParams } from 'next/navigation';
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  List,
  Loader2,
  Minus,
  Plus,
  X,
} from 'lucide-react';
import { getErrorMessage, readApiJson, request } from '@/lib/api';
import { fetchReadingProgress, saveReadingProgress } from '@/lib/reading-progress';
import { useServerStore } from '@/lib/store/server';

interface TxtChapter {
  index: number;
  title: string;
  chars: number;
}

interface ChaptersResponse {
  err?: string;
  msg?: string;
  book_id?: number;
  encoding?: string;
  chapters?: TxtChapter[];
  total?: number;
}

interface ContentResponse {
  err?: string;
  msg?: string;
  chapter?: number;
  title?: string;
  text?: string;
  prev?: number;
  next?: number;
  total?: number;
}

interface DetailResponse {
  err?: string;
  msg?: string;
  book?: { id?: string | number; title?: string; author?: string };
}

function progressChapter(location: string | undefined): number {
  const match = location?.match(/^txt:chapter:(\d+)$/);
  return match ? Number(match[1]) : 0;
}

function TxtReaderContent() {
  const searchParams = useSearchParams();
  const router = useRouter();
  const bookId = searchParams.get('id') || '';
  const serverUrl = useServerStore((state) => state.serverUrl);

  const [bookTitle, setBookTitle] = useState('TXT 阅读');
  const [chapters, setChapters] = useState<TxtChapter[]>([]);
  const [chapter, setChapter] = useState(0);
  const [chapterTitle, setChapterTitle] = useState('');
  const [text, setText] = useState('');
  const [fontSize, setFontSize] = useState(21);
  const [tocOpen, setTocOpen] = useState(false);
  const [loading, setLoading] = useState(true);
  const [turning, setTurning] = useState(false);
  const [message, setMessage] = useState('');
  const contentRef = useRef<HTMLDivElement>(null);
  const restoredRef = useRef(false);
  const loadSeqRef = useRef(0);

  useEffect(() => {
    if (!bookId || !serverUrl) {
      setMessage('缺少书籍 ID 或服务器连接信息。');
      setLoading(false);
      return;
    }

    const controller = new AbortController();
    let active = true;

    (async () => {
      try {
        const [detailResponse, chaptersResponse, progress] = await Promise.all([
          request(`${serverUrl}/api/book/${encodeURIComponent(bookId)}`, {
            credentials: 'include',
            signal: controller.signal,
          }),
          request(`${serverUrl}/api/book/${encodeURIComponent(bookId)}/txt/chapters`, {
            credentials: 'include',
            signal: controller.signal,
          }),
          fetchReadingProgress(bookId, controller.signal),
        ]);
        const detail = await readApiJson<DetailResponse>(detailResponse);
        const list = await readApiJson<ChaptersResponse>(chaptersResponse);
        if (!active) return;
        if (detail.err && detail.err !== 'ok') throw new Error(detail.msg || detail.err);
        if (list.err && list.err !== 'ok') throw new Error(list.msg || list.err);

        const loadedChapters = list.chapters || [];
        if (!loadedChapters.length) throw new Error('这本书还没有可阅读的章节。');
        const restored = progressChapter(progress?.location);
        const initial = restored >= 0 && restored < loadedChapters.length ? restored : 0;
        setBookTitle(detail.book?.title || 'TXT 阅读');
        setChapters(loadedChapters);
        setChapter(initial);
        restoredRef.current = true;
      } catch (error) {
        if (!active || controller.signal.aborted) return;
        setMessage(getErrorMessage(error) || '加载 TXT 书籍失败。');
        setLoading(false);
      }
    })();

    return () => {
      active = false;
      controller.abort();
    };
  }, [bookId, serverUrl]);

  useEffect(() => {
    if (!bookId || !serverUrl || !chapters.length) return;
    const seq = ++loadSeqRef.current;
    const controller = new AbortController();
    setTurning(true);

    (async () => {
      try {
        const response = await request(
          `${serverUrl}/api/book/${encodeURIComponent(bookId)}/txt/content?chapter=${chapter}`,
          { credentials: 'include', signal: controller.signal },
        );
        const data = await readApiJson<ContentResponse>(response);
        if (controller.signal.aborted || seq !== loadSeqRef.current) return;
        if (data.err && data.err !== 'ok') throw new Error(data.msg || data.err);
        setChapterTitle(data.title || chapters[chapter]?.title || '');
        setText(data.text || '');
        setMessage('');
        contentRef.current?.scrollTo({ top: 0 });

        // Restoring the saved chapter is not a new user action; do not echo it
        // back to the server with a fresh timestamp.
        if (restoredRef.current) {
          restoredRef.current = false;
        } else {
          void saveReadingProgress(bookId, {
            schema: 'moke.readest.progress.v1',
            reader: 'readest',
            moke_book_id: String(bookId),
            location: `txt:chapter:${chapter}`,
            section_href: `txt://chapter/${chapter}`,
            chapter: data.title || chapters[chapter]?.title,
            progress: Math.round(((chapter + 1) / chapters.length) * 1000) / 10,
            fraction: (chapter + 1) / chapters.length,
            updated_at: new Date().toISOString(),
          });
        }
      } catch (error) {
        if (controller.signal.aborted || seq !== loadSeqRef.current) return;
        setMessage(getErrorMessage(error) || '加载章节失败。');
      } finally {
        if (seq === loadSeqRef.current) {
          setTurning(false);
          setLoading(false);
        }
      }
    })();

    return () => controller.abort();
  }, [bookId, serverUrl, chapter, chapters]);

  const goChapter = useCallback((next: number) => {
    if (next < 0 || next >= chapters.length) return;
    setChapter(next);
    setTocOpen(false);
  }, [chapters.length]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'ArrowLeft') goChapter(chapter - 1);
      if (event.key === 'ArrowRight') goChapter(chapter + 1);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [chapter, goChapter]);

  const backToDetail = () => router.push(`/detail?id=${encodeURIComponent(bookId)}`);

  return (
    <div className="fixed inset-0 z-[4000] flex flex-col bg-background text-foreground">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-border px-3 md:px-5">
        <button
          type="button"
          onClick={backToDetail}
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg hover:bg-muted"
          aria-label="返回书籍详情"
        >
          <ArrowLeft className="h-5 w-5" />
        </button>
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-semibold">{bookTitle}</p>
          <p className="truncate text-xs text-muted-foreground">
            {chapterTitle || `第 ${chapter + 1} / ${chapters.length || 0} 章`}
          </p>
        </div>
        <div className="hidden items-center gap-1 sm:flex">
          <button
            type="button"
            onClick={() => setFontSize((size) => Math.max(15, size - 1))}
            className="flex h-9 w-9 items-center justify-center rounded-lg hover:bg-muted"
            aria-label="缩小字号"
          >
            <Minus className="h-4 w-4" />
          </button>
          <span className="w-9 text-center text-xs text-muted-foreground">{fontSize}</span>
          <button
            type="button"
            onClick={() => setFontSize((size) => Math.min(32, size + 1))}
            className="flex h-9 w-9 items-center justify-center rounded-lg hover:bg-muted"
            aria-label="放大字号"
          >
            <Plus className="h-4 w-4" />
          </button>
        </div>
        <button
          type="button"
          onClick={() => setTocOpen((open) => !open)}
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg hover:bg-muted"
          aria-label="章节目录"
        >
          {tocOpen ? <X className="h-5 w-5" /> : <List className="h-5 w-5" />}
        </button>
      </header>

      {loading ? (
        <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
          <Loader2 className="h-5 w-5 animate-spin" />
          正在打开书籍…
        </div>
      ) : (
        <div className="relative flex min-h-0 flex-1">
          <main
            ref={contentRef}
            className="min-w-0 flex-1 overflow-y-auto px-5 py-7 md:px-[max(1.25rem,calc((100vw-760px)/2))]"
          >
            {message && (
              <div className="mb-5 rounded-xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                {message}
              </div>
            )}
            {turning ? (
              <div className="flex justify-center py-16">
                <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
              </div>
            ) : (
              <article
                className="mx-auto max-w-[760px] whitespace-pre-wrap break-words font-serif"
                style={{ fontSize, lineHeight: 1.9 }}
              >
                {text || '本章暂无正文。'}
              </article>
            )}
          </main>

          {tocOpen && (
            <aside className="absolute inset-y-0 right-0 z-10 flex w-[min(86vw,340px)] flex-col border-l border-border bg-background shadow-2xl">
              <div className="border-b border-border px-4 py-3 text-sm font-semibold">章节目录</div>
              <div className="min-h-0 flex-1 overflow-y-auto py-2">
                {chapters.map((item) => (
                  <button
                    key={item.index}
                    type="button"
                    onClick={() => goChapter(item.index)}
                    className={`block w-full px-4 py-3 text-left text-sm hover:bg-muted ${
                      item.index === chapter ? 'bg-primary/10 font-semibold text-primary' : ''
                    }`}
                  >
                    <span className="line-clamp-2">{item.title}</span>
                  </button>
                ))}
              </div>
            </aside>
          )}
        </div>
      )}

      <footer className="flex h-16 shrink-0 items-center justify-between gap-3 border-t border-border px-4 md:px-8">
        <button
          type="button"
          onClick={() => goChapter(chapter - 1)}
          disabled={chapter <= 0}
          className="inline-flex items-center gap-1 rounded-lg border border-border px-3 py-2 text-sm disabled:opacity-40"
        >
          <ChevronLeft className="h-4 w-4" />
          上一章
        </button>
        <span className="text-xs text-muted-foreground">
          {chapters.length ? `${chapter + 1} / ${chapters.length}` : '—'}
        </span>
        <button
          type="button"
          onClick={() => goChapter(chapter + 1)}
          disabled={chapter >= chapters.length - 1}
          className="inline-flex items-center gap-1 rounded-lg border border-border px-3 py-2 text-sm disabled:opacity-40"
        >
          下一章
          <ChevronRight className="h-4 w-4" />
        </button>
      </footer>
    </div>
  );
}

export default function TxtReaderPage() {
  return (
    <Suspense
      fallback={
        <div className="flex h-screen items-center justify-center bg-background text-foreground">
          <Loader2 className="h-6 w-6 animate-spin" />
        </div>
      }
    >
      <TxtReaderContent />
    </Suspense>
  );
}
