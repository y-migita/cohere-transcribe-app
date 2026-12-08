//go:build darwin

package mic

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AVFoundation -framework Foundation
#import <AVFoundation/AVFoundation.h>

// 0: 未確認 1: 制限 2: 拒否 3: 許可(AVAuthorizationStatus)
static int micAuthStatus(void) {
	return (int)[AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
}

// 許可ダイアログを出して、答えが出るまで待つ(メインスレッドから呼ばないこと)
static int micRequestAccess(void) {
	dispatch_semaphore_t sem = dispatch_semaphore_create(0);
	__block int granted = 0;
	[AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL ok) {
		granted = ok ? 1 : 0;
		dispatch_semaphore_signal(sem);
	}];
	dispatch_semaphore_wait(sem, DISPATCH_TIME_FOREVER);
	return granted;
}
*/
import "C"

import "errors"

// ErrPermissionDenied はマイクの使用が許可されていないときのエラーです。
var ErrPermissionDenied = errors.New("マイクの使用が許可されていません。「システム設定 > プライバシーとセキュリティ > マイク」で Live Transcribe を許可してください")

var errPermissionRestricted = errors.New("このMacではマイクの使用が制限されています(管理者の設定やペアレンタルコントロール)")

func checkPermission() error {
	switch C.micAuthStatus() {
	case 3:
		return nil
	case 0:
		if C.micRequestAccess() == 1 {
			return nil
		}
		return ErrPermissionDenied
	case 1:
		return errPermissionRestricted
	default:
		return ErrPermissionDenied
	}
}
