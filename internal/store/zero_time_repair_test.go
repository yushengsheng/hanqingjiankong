package store
import("context";"path/filepath";"testing";"time";"marketwatch/internal/model")
func TestRepairRecordEventNormalizesZeroTimeBeforeEncoding(t *testing.T){
 s,err:=Open(filepath.Join(t.TempDir(),"zero.db"));if err!=nil{t.Fatal(err)};defer s.Close()
 if err:=s.RecordEvent(context.Background(),model.Event{ID:"zero"},false);err!=nil{t.Fatal(err)}
 list,err:=s.RecentEvents(context.Background(),1);if err!=nil||len(list)!=1||list[0].CreatedAt.IsZero()||list[0].ExpiresAt.Before(time.Now()){t.Fatalf("zero event timestamps persist: %+v %v",list,err)}
}
