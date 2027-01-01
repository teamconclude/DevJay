#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

// Foundation raises an exception, which ends the app, for a nil string. Folder
// names need not be valid UTF-8, and saved references can be damaged.
static NSURL *folder_url(const char *path) {
    return path && *path ? [NSURL fileURLWithFileSystemRepresentation:path isDirectory:YES relativeToURL:nil] : nil;
}

char *devjay_folder_bookmark(const char *path) {
    @autoreleasepool {
        NSURL *url = folder_url(path);
        NSData *data = [url bookmarkDataWithOptions:NSURLBookmarkCreationWithoutImplicitSecurityScope includingResourceValuesForKeys:nil relativeToURL:nil error:nil];
        return data ? strdup([data base64EncodedStringWithOptions:0].UTF8String) : NULL;
    }
}

char *devjay_folder_reference(const char *path) {
    @autoreleasepool {
        NSURL *url = folder_url(path).fileReferenceURL;
        return url ? strdup(url.absoluteString.UTF8String) : NULL;
    }
}
char *devjay_resolve_folder_reference(const char *reference) {
    @autoreleasepool {
        NSURL *url = [NSURL URLWithString:(reference ? [NSString stringWithUTF8String:reference] : nil) ?: @""];
        NSURL *path = url.isFileReferenceURL ? url.filePathURL : nil;
        return path ? strdup(path.fileSystemRepresentation) : NULL;
    }
}
char *devjay_folder_volume(const char *path) {
    @autoreleasepool {
        NSURL *url = folder_url(path);
        NSString *uuid = nil;
        [url getResourceValue:&uuid forKey:NSURLVolumeUUIDStringKey error:nil];
        return [uuid isKindOfClass:NSString.class] ? strdup(uuid.UTF8String) : NULL;
    }
}

char *devjay_resolve_folder(const char *bookmark) {
    @autoreleasepool {
        NSData *data = [[[NSData alloc] initWithBase64EncodedString:(bookmark ? [NSString stringWithUTF8String:bookmark] : nil) ?: @"" options:0] autorelease];
        if (!data.length) return NULL;
        BOOL stale = NO;
        NSURL *url = [NSURL URLByResolvingBookmarkData:data
            options:NSURLBookmarkResolutionWithoutUI | NSURLBookmarkResolutionWithoutMounting
            relativeToURL:nil bookmarkDataIsStale:&stale error:nil];
        return url.isFileURL ? strdup(url.fileSystemRepresentation) : NULL;
    }
}
