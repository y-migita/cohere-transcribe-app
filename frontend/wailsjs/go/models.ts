export namespace asr {
	
	export class Word {
	    word: string;
	    start: number;
	    end: number;
	
	    static createFrom(source: any = {}) {
	        return new Word(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.word = source["word"];
	        this.start = source["start"];
	        this.end = source["end"];
	    }
	}

}

export namespace live {
	
	export class Utterance {
	    speaker: number;
	    start: number;
	    end: number;
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new Utterance(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.speaker = source["speaker"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.text = source["text"];
	    }
	}
	export class Segment {
	    seq: number;
	    start: number;
	    end: number;
	    // Go type: time
	    wallTime: any;
	    status: string;
	    text: string;
	    words?: asr.Word[];
	    utterances?: Utterance[];
	    error?: string;
	    attempts: number;
	    rev: number;
	
	    static createFrom(source: any = {}) {
	        return new Segment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seq = source["seq"];
	        this.start = source["start"];
	        this.end = source["end"];
	        this.wallTime = this.convertValues(source["wallTime"], null);
	        this.status = source["status"];
	        this.text = source["text"];
	        this.words = this.convertValues(source["words"], asr.Word);
	        this.utterances = this.convertValues(source["utterances"], Utterance);
	        this.error = source["error"];
	        this.attempts = source["attempts"];
	        this.rev = source["rev"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SegmentEdit {
	    start: number;
	    end: number;
	    text: string;
	    utterances: Utterance[];
	
	    static createFrom(source: any = {}) {
	        return new SegmentEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.start = source["start"];
	        this.end = source["end"];
	        this.text = source["text"];
	        this.utterances = this.convertValues(source["utterances"], Utterance);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class ModelStatus {
	    id: string;
	    kind: string;
	    name: string;
	    description: string;
	    repo: string;
	    file: string;
	    size: number;
	    license: string;
	    licenseUrl: string;
	    maxSpeakers?: number;
	    installed: boolean;
	    downloading: boolean;
	    done: number;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ModelStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.repo = source["repo"];
	        this.file = source["file"];
	        this.size = source["size"];
	        this.license = source["license"];
	        this.licenseUrl = source["licenseUrl"];
	        this.maxSpeakers = source["maxSpeakers"];
	        this.installed = source["installed"];
	        this.downloading = source["downloading"];
	        this.done = source["done"];
	        this.error = source["error"];
	    }
	}
	export class SettingsView {
	    model: string;
	    diarize: boolean;
	    diarizer: string;
	    language: string;
	    deviceId: string;
	    saveDir: string;
	    minSeconds: number;
	    maxSeconds: number;
	
	    static createFrom(source: any = {}) {
	        return new SettingsView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.diarize = source["diarize"];
	        this.diarizer = source["diarizer"];
	        this.language = source["language"];
	        this.deviceId = source["deviceId"];
	        this.saveDir = source["saveDir"];
	        this.minSeconds = source["minSeconds"];
	        this.maxSeconds = source["maxSeconds"];
	    }
	}
	export class Status {
	    state: string;
	    backlog: number;
	    file: string;
	    title: string;
	    startedAt: string;
	    error: string;
	    segments: live.Segment[];
	    rec: number;
	    rev: number;
	    errorId: number;
	    imported: number;
	    speakers: number;
	    audio: string;
	    editable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.backlog = source["backlog"];
	        this.file = source["file"];
	        this.title = source["title"];
	        this.startedAt = source["startedAt"];
	        this.error = source["error"];
	        this.segments = this.convertValues(source["segments"], live.Segment);
	        this.rec = source["rec"];
	        this.rev = source["rev"];
	        this.errorId = source["errorId"];
	        this.imported = source["imported"];
	        this.speakers = source["speakers"];
	        this.audio = source["audio"];
	        this.editable = source["editable"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace mic {
	
	export class Device {
	    id: string;
	    name: string;
	    isDefault: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Device(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.isDefault = source["isDefault"];
	    }
	}

}

