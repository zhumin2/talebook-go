// Flutter 原生阅读页示例：EPUB/TXT 都是纯文本，同一个 Widget 通吃
// 关键点：没有 WebView、没有 iframe，阅读页就是社区自己的页面。

import 'package:flutter/material.dart';
import 'book_api.dart';

class CommunityReaderPage extends StatefulWidget {
  final BookService books;
  final String stableId;
  final String title;
  final int initialChapter;

  const CommunityReaderPage({
    super.key,
    required this.books,
    required this.stableId,
    required this.title,
    this.initialChapter = 0,
  });

  @override
  State<CommunityReaderPage> createState() => _CommunityReaderPageState();
}

class _CommunityReaderPageState extends State<CommunityReaderPage> {
  late int _chapter;
  List<dynamic> _toc = [];
  String _text = '';
  String _chapterTitle = '';
  int _total = 0;
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    _chapter = widget.initialChapter;
    _load();
  }

  Future<void> _load() async {
    setState(() => _loading = true);
    final toc = await widget.books.chapters(widget.stableId);
    final data = await widget.books.chapterText(widget.stableId, _chapter);
    setState(() {
      _toc = toc;
      _text = data['text'] as String;
      _chapterTitle = data['title'] as String;
      _total = data['total'] as int;
      _loading = false;
    });
    // 同步进度到社区：社区后端收到 Webhook 后可生成动态
    await widget.books.saveProgress(
      widget.stableId,
      chapter: _chapter,
      offset: 0,
      percent: _total == 0 ? 0 : (_chapter + 1) / _total,
    );
  }

  void _goto(int index) {
    if (index < 0 || index >= _toc.length) return;
    setState(() => _chapter = index);
    _load();
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: Text(widget.title),
        actions: [
          IconButton(
            icon: const Icon(Icons.bookmark_border),
            tooltip: '加入书架',
            onPressed: () => widget.books.toggleShelf(widget.stableId, add: true),
          ),
        ],
      ),
      drawer: Drawer(
        child: ListView.builder(
          itemCount: _toc.length,
          itemBuilder: (context, i) => ListTile(
            title: Text(_toc[i]['title'] as String),
            selected: i == _chapter,
            onTap: () {
              _goto(i);
              Navigator.pop(context);
            },
          ),
        ),
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : SingleChildScrollView(
              padding: const EdgeInsets.all(20),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(_chapterTitle, style: Theme.of(context).textTheme.headlineSmall),
                  const SizedBox(height: 16),
                  SelectableText(
                    _text,
                    style: const TextStyle(fontSize: 17, height: 1.8),
                  ),
                  const SizedBox(height: 32),
                  Row(
                    mainAxisAlignment: MainAxisAlignment.spaceBetween,
                    children: [
                      OutlinedButton(
                        onPressed: _chapter > 0 ? () => _goto(_chapter - 1) : null,
                        child: const Text('上一章'),
                      ),
                      OutlinedButton(
                        onPressed: _chapter < _toc.length - 1 ? () => _goto(_chapter + 1) : null,
                        child: const Text('下一章'),
                      ),
                    ],
                  ),
                ],
              ),
            ),
    );
  }
}
