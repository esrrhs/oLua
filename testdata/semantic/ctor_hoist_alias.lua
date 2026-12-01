local function f()
    local prev
    local ids=0
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        local a=record
        if prev and rawequal(prev,a) then
            ids=ids+1
        end
        prev=a
        sum=sum+a.x+record.y
    end
    return sum,ids
end
return f()
