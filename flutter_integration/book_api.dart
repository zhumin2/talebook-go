// Dart / Flutter 接入示例：把 Go 读书服务接进自研社区
// 依赖：http ^1.2.0（Flutter 项目 pubspec.yaml 中添加）
//
// 说明：社区后端签发 HS256 JWT（secret 与 Go 服务 TALEBOOK_JWT_SECRET 一致），
// Flutter 只需把登录后的 token 传给此类，不需要知道 secret。

import 'dart:convert';
import 'package:http/http.dart' as http;

class BookService {
  final String baseUrl;
  final String? communityToken;
  final http.Client _client = http.Client();

  BookService({this.baseUrl = 'http://127.0.0.1:8081', this.communityToken});

  Map<String, String> get _headers => {
        'Content-Type': 'application/json',
        if (communityToken != null) 'Authorization': 'Bearer $communityToken',
      };

  Future<Map<String, dynamic>> _get(String path) async {
    final resp = await _client.get(Uri.parse('$baseUrl$path'), headers: _headers);
    if (resp.statusCode != 200) {
      throw Exception('读书服务返回 ${resp.statusCode}: ${resp.body}');
    }
    return jsonDecode(utf8.decode(resp.bodyBytes)) as Map<String, dynamic>;
  }

  Future<Map<String, dynamic>> _post(String path, Object body) async {
    final resp = await _client.post(
      Uri.parse('$baseUrl$path'),
      headers: _headers,
      body: jsonEncode(body),
    );
    if (resp.statusCode != 200) {
      throw Exception('读书服务返回 ${resp.statusCode}: ${resp.body}');
    }
    return jsonDecode(utf8.decode(resp.bodyBytes)) as Map<String, dynamic>;
  }

  // 书库列表 / 搜索：社区书架页与帖子里的书卡都用这个
  Future<List<dynamic>> books({String query = '', int page = 1, int size = 20}) async {
    final data = await _get('/v1/books?q=${Uri.encodeComponent(query)}&page=$page&size=$size');
    return data['items'] as List<dynamic>;
  }

  // 书详情
  Future<Map<String, dynamic>> book(String stableId) async {
    final data = await _get('/v1/books/$stableId');
    return data['book'] as Map<String, dynamic>;
  }

  // 封面 URL：直接交给 Image.network()，走社区自己的缓存策略
  String coverUrl(String stableId) => '$baseUrl/v1/books/$stableId/cover';

  // 章节目录：阅读页侧边栏用
  Future<List<dynamic>> chapters(String stableId) async {
    final data = await _get('/v1/books/$stableId/chapters');
    return data['chapters'] as List<dynamic>;
  }

  // 章节纯文本：Flutter 原生渲染，不用 WebView
  Future<Map<String, dynamic>> chapterText(String stableId, int chapter) async {
    final data = await _get('/v1/books/$stableId/content?chapter=$chapter');
    return {
      'title': data['title'],
      'text': data['text'],
      'index': data['chapter'],
      'prev': data['prev'],
      'next': data['next'],
      'total': data['total'],
    };
  }

  // 同步阅读进度：翻页或退出阅读页时调用，社区后端会收到 Webhook
  Future<void> saveProgress(String stableId, {
    required int chapter,
    required int offset,
    required double percent,
    String status = 'reading',
  }) async {
    await _post('/v1/books/$stableId/progress', {
      'chapter': chapter,
      'offset': offset,
      'percent': percent,
      'status': status,
    });
  }

  // 加入 / 移出书架
  Future<bool> toggleShelf(String stableId, {required bool add}) async {
    final resp = await (add
        ? _client.post(Uri.parse('$baseUrl/v1/me/shelf/$stableId'), headers: _headers)
        : _client.delete(Uri.parse('$baseUrl/v1/me/shelf/$stableId'), headers: _headers));
    final data = jsonDecode(utf8.decode(resp.bodyBytes)) as Map<String, dynamic>;
    return data['in_shelf'] as bool;
  }

  // 我的书架 + 进度：进入社区"我的"页面时合并展示
  Future<Map<String, dynamic>> me() => _get('/v1/me');

  // 社区阅读榜
  Future<List<dynamic>> leaderboard() async {
    final data = await _get('/v1/leaderboard');
    return data['rows'] as List<dynamic>;
  }
}
