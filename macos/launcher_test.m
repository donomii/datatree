#define main datatreeAppMain
#import "DatatreeLauncher.m"
#undef main

int main(void) {
    @autoreleasepool {
        DatatreeAppDelegate *delegate = [[DatatreeAppDelegate alloc] init];
        NSMutableData *pending = [NSMutableData data];
        NSData *data = [[NSFileHandle fileHandleWithStandardInput] readDataToEndOfFile];
        for (NSUInteger i = 0; i < data.length; i++) {
            [delegate handleOutputData:[data subdataWithRange:NSMakeRange(i, 1)] pending:pending];
            if (i + 1 < data.length && delegate.activeURL != nil) {
                NSLog(@"Launcher published an incomplete server URL: %@", delegate.activeURL);
                return 1;
            }
        }
        if (delegate.activeURL == nil) {
            NSLog(@"Launcher did not recognize the serving URL");
            return 1;
        }
        puts(delegate.activeURL.UTF8String);
        return 0;
    }
}
