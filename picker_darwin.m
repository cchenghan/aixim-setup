#import <Cocoa/Cocoa.h>
#include <string.h>

// The HTTP handler runs off the main thread. AppKit owns the modal loop.
int aiximSelectConfigFolder(int codex, char **path) {
    __block int result = -1;
    void (^choose)(void) = ^{
        @autoreleasepool {
            NSOpenPanel *panel = [NSOpenPanel openPanel];
            panel.message = codex ? @"选择 Codex 的配置文件夹（config.toml 所在位置）"
                                  : @"选择 Claude Code 的配置文件夹（settings.json 所在位置）";
            panel.prompt = @"选择文件夹";
            panel.canChooseFiles = NO;
            panel.canChooseDirectories = YES;
            panel.canCreateDirectories = NO;
            panel.allowsMultipleSelection = NO;
            panel.showsHiddenFiles = YES;
            NSModalResponse response = [panel runModal];
            if (response == NSModalResponseCancel) {
                result = 0;
            } else if (response == NSModalResponseOK && panel.URL.isFileURL) {
                const char *selected = panel.URL.fileSystemRepresentation;
                if (selected != NULL && (*path = strdup(selected)) != NULL) {
                    result = 1;
                }
            }
        }
    };
    if ([NSThread isMainThread]) {
        choose();
    } else {
        dispatch_sync(dispatch_get_main_queue(), choose);
    }
    return result;
}
