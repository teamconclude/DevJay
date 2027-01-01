// Loads the real page over the same custom scheme as the app. A policy that
// blocked DevJay's own modules or calls would leave every window blank.
#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

static NSString *frontend = @"cmd/devjay/frontend";
static NSMutableArray<NSString *> *requests;

@interface Assets : NSObject <WKURLSchemeHandler>
@end
@implementation Assets
- (void)webView:(WKWebView *)view startURLSchemeTask:(id<WKURLSchemeTask>)task {
    NSString *path = task.request.URL.path;
    [requests addObject:path ?: @""];
    NSString *type = @"text/html"; NSData *data = nil;
    if ([path isEqualToString:@"/wails/runtime.js"]) {
        type = @"text/javascript";
        data = [@"const call=()=>fetch(location.origin+'/wails/runtime',{method:'POST',body:'{}'});"
                 "export const Events={On(){return()=>{}},Emit:call};export const Window={};" dataUsingEncoding:NSUTF8StringEncoding];
    } else if ([path isEqualToString:@"/wails/runtime"]) {
        type = @"application/json"; data = [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
    } else {
        if (path.length < 2) path = @"/index.html";
        data = [NSData dataWithContentsOfFile:[frontend stringByAppendingString:path]];
        if ([path hasSuffix:@".js"]) type = @"text/javascript";
        if ([path hasSuffix:@".css"]) type = @"text/css";
    }
    NSHTTPURLResponse *response = [[NSHTTPURLResponse alloc] initWithURL:task.request.URL statusCode:data ? 200 : 404
        HTTPVersion:@"HTTP/1.1" headerFields:@{@"Content-Type": type}];
    [task didReceiveResponse:response]; [task didReceiveData:data ?: NSData.data]; [task didFinish];
    [response release];
}
- (void)webView:(WKWebView *)view stopURLSchemeTask:(id<WKURLSchemeTask>)task {}
@end

static id evaluate(WKWebView *view, NSString *body) {
    __block id value = nil; __block BOOL done = NO;
    [view callAsyncJavaScript:body arguments:nil inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:^(id result, NSError *error) {
        value = [(result ?: error.description ?: @"none") retain]; done = YES;
    }];
    NSDate *limit = [NSDate dateWithTimeIntervalSinceNow:10];
    while (!done && limit.timeIntervalSinceNow > 0) [NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:.01]];
    return [value autorelease];
}
static int failures = 0;
static void expect(BOOL passed, NSString *message, id detail) {
    if (!passed) { failures++; fprintf(stderr, "FAIL: %s: %s\n", message.UTF8String, [detail description].UTF8String); }
}

int main(void) { @autoreleasepool {
    [NSApplication sharedApplication];
    requests = [NSMutableArray new];
    WKWebViewConfiguration *configuration = [[WKWebViewConfiguration new] autorelease];
    configuration.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
    [configuration setURLSchemeHandler:[[Assets new] autorelease] forURLScheme:@"wails"];
    WKUserScript *watch = [[[WKUserScript alloc] initWithSource:@"window.blocked=[];document.addEventListener('securitypolicyviolation',e=>blocked.push(e.violatedDirective+' '+e.blockedURI));"
        injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES] autorelease];
    [configuration.userContentController addUserScript:watch];
    WKWebView *view = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 600, 400) configuration:configuration];
    [view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:@"wails://localhost/?settings"]]];
    NSDate *limit = [NSDate dateWithTimeIntervalSinceNow:15];
    while (![requests containsObject:@"/wails/runtime"] && limit.timeIntervalSinceNow > 0)
        [NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:.01]];
    expect([requests containsObject:@"/wails/runtime"], @"the page could not call the app", requests);
    id own = evaluate(view, @"return JSON.stringify(blocked)");
    expect([own isEqual:@"[]"], @"the policy blocks DevJay itself", own);
    id content = evaluate(view, @"return document.getElementById('app').childElementCount");
    expect([content isKindOfClass:NSNumber.class] && [content intValue] > 0, @"the page is empty", content);
    id styled = evaluate(view, @"const n=document.createElement('p');n.setAttribute('style','width:37px');n.style.height='5px';document.body.append(n);return getComputedStyle(n).width");
    expect([styled isEqual:@"37px"], @"inline sizes are blocked", styled);
    id icon = evaluate(view, @"return await new Promise(r=>{const i=new Image();i.onload=()=>r('ok');i.onerror=()=>r('blocked');i.src='data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7'})");
    expect([icon isEqual:@"ok"], @"application icons are blocked", icon);
    id script = evaluate(view, @"window.injected=false;const d=document.createElement('div');d.innerHTML='<img src=x onerror=\"window.injected=true\">';document.body.append(d);const s=document.createElement('script');s.textContent='window.injected=true';document.body.append(s);await new Promise(r=>setTimeout(r,300));return window.injected");
    expect([script isEqual:@NO], @"an injected script ran", script);
    id remote = evaluate(view, @"try{await fetch('https://example.invalid/');return 'sent'}catch{await new Promise(r=>setTimeout(r,50));return blocked.some(b=>b.startsWith('connect-src'))?'blocked':'not blocked'}");
    expect([remote isEqual:@"blocked"], @"the page can contact other servers", remote);
    printf("content policy: %s\n", failures ? "FAILED" : "ok");
    return failures ? 1 : 0;
} }
